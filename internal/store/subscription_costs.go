package store

import (
	"context"
	"encoding/json"
	"time"
)

// SubscriptionCost is what a subscription really came to over the last
// twelve months, as paid: its renewals, their extra costs, less what was
// refunded (in part, off a renewal; in full, the renewal gone).
type SubscriptionCost struct {
	// Monthly is that a month, over the months it ran in them: each
	// renewal (with its extra costs) spread over its cycle, up to the next
	// renewal. A cycle refunded in full is one with nothing paid.
	Monthly float64 `json:"monthly"`
	// Months is how many of the twelve that covers.
	Months float64 `json:"months"`
	// Extra is what its extra costs paid in them came to.
	Extra float64 `json:"extra,omitempty"`
	// Refunded is what was paid back in them.
	Refunded float64 `json:"refunded,omitempty"`
}

// SubscriptionCosts are what each of a ledger's subscriptions came to over
// the twelve months up to today, by its id; none for one with no renewal
// confirmed in them. In the ledger's currency.
func (s *Store) SubscriptionCosts(ctx context.Context, ledgerID int64, today time.Time) (map[int64]SubscriptionCost, error) {
	// The twelve months up to today, through it: from the day after the same day a year ago.
	from := today.AddDate(-1, 0, 1)
	to := today.AddDate(0, 0, 1)
	type renewal struct {
		id       int64
		due      time.Time
		cents    int64
		extraOf  int64
		date     string
		refunded int64
	}
	nexts := map[int64]time.Time{}
	rows, err := s.db.QueryContext(ctx, `SELECT id, next_date FROM subscriptions WHERE ledger_id = ?`, ledgerID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int64
		var next string
		if err := rows.Scan(&id, &next); err != nil {
			rows.Close()
			return nil, err
		}
		if d, err := ParseDate(next); err == nil {
			nexts[id] = d
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Each one's renewals by when they were due (skipped ones too: a cycle
	// with nothing paid), and the extra costs of each.
	cycles := map[int64][]renewal{}
	extras := map[int64]int64{}
	out := map[int64]SubscriptionCost{}
	rows, err = s.db.QueryContext(ctx, `SELECT r.id, r.subscription_id, r.due_date, COALESCE(r.amount, 0), COALESCE(r.extra_of, 0), r.date, r.refunded
		FROM subscription_renewals r JOIN subscriptions s ON s.id = r.subscription_id
		WHERE s.ledger_id = ? ORDER BY r.subscription_id, r.due_date, r.id`, ledgerID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var r renewal
		var sub int64
		var due string
		if err := rows.Scan(&r.id, &sub, &due, &r.cents, &r.extraOf, &r.date, &r.refunded); err != nil {
			rows.Close()
			return nil, err
		}
		inWindow := r.date >= from.Format(dateLayout) && r.date <= today.Format(dateLayout)
		c := out[sub]
		if inWindow {
			c.Refunded += fromCents(r.refunded)
		}
		if r.extraOf != 0 {
			extras[r.extraOf] += r.cents
			if inWindow {
				c.Extra += fromCents(r.cents)
			}
		} else if r.due, err = ParseDate(due); err == nil {
			cycles[sub] = append(cycles[sub], r)
		}
		out[sub] = c
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Refunded in full: the renewal's gone, its refund in the history (unless taken back since).
	if err := s.fullRefunds(ctx, ledgerID, from, out); err != nil {
		return nil, err
	}

	for sub, rs := range cycles {
		var paid, months float64
		for i, r := range rs {
			end, ok := nexts[sub]
			if i+1 < len(rs) {
				end, ok = rs[i+1].due, true
			}
			if !ok || !end.After(r.due) {
				continue
			}
			// The part of its cycle in the twelve months.
			lo, hi := later(r.due, from), earlier(end, to)
			if !hi.After(lo) {
				continue
			}
			share := hi.Sub(lo).Hours() / end.Sub(r.due).Hours()
			paid += share * fromCents(r.cents+extras[r.id])
			months += share * monthsBetween(r.due, end)
		}
		c := out[sub]
		if months > 0 {
			c.Monthly, c.Months = roundCents(paid/months), roundCents(months)
		}
		c.Extra, c.Refunded = roundCents(c.Extra), roundCents(c.Refunded)
		out[sub] = c
	}
	for sub, c := range out {
		if c.Months == 0 {
			delete(out, sub)
		}
	}
	return out, nil
}

// fullRefunds adds to each subscription's Refunded its renewals refunded in
// full since from, as its history has them: from a balance, or with their
// entry; less those brought back since.
func (s *Store) fullRefunds(ctx context.Context, ledgerID int64, from time.Time, out map[int64]SubscriptionCost) error {
	rows, err := s.db.QueryContext(ctx, `SELECT ev.subscription_id, ev.action, ev.changes, ev.created_at
		FROM subscription_events ev JOIN subscriptions s ON s.id = ev.subscription_id
		WHERE s.ledger_id = ? AND ev.action IN (?, ?, ?, ?) ORDER BY ev.id`,
		ledgerID, SubscriptionRefunded, SubscriptionEntryDeleted, SubscriptionRestored, SubscriptionEntryRestored)
	if err != nil {
		return err
	}
	defer rows.Close()
	type refund struct {
		amount float64
		at     time.Time
	}
	refunds := map[int64]map[string]refund{} // by subscription, then by the renewal's due date
	for rows.Next() {
		var sub int64
		var action, changes, at string
		if err := rows.Scan(&sub, &action, &changes, &at); err != nil {
			return err
		}
		var c map[string][]any
		if json.Unmarshal([]byte(changes), &c) != nil {
			continue
		}
		due := side(c["due_date"])
		if due == "" {
			continue
		}
		if refunds[sub] == nil {
			refunds[sub] = map[string]refund{}
		}
		switch action {
		case SubscriptionRefunded, SubscriptionEntryDeleted:
			if action == SubscriptionEntryDeleted && c["refunded"] == nil {
				continue // deleted, not refunded
			}
			var amount float64
			for _, v := range c["paid"] {
				if f, ok := v.(float64); ok {
					amount = f
				}
			}
			t, _ := time.Parse(time.RFC3339, at)
			refunds[sub][due] = refund{amount, t}
		default:
			delete(refunds[sub], due)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for sub, byDue := range refunds {
		for _, r := range byDue {
			if !r.at.Before(from) {
				c := out[sub]
				c.Refunded += r.amount
				out[sub] = c
			}
		}
	}
	return nil
}

// side is a change's value, before or after: whichever is a string.
func side(v []any) string {
	for _, x := range v {
		if s, ok := x.(string); ok && s != "" {
			return s
		}
	}
	return ""
}

// monthsBetween is how many months from a to b: whole ones on a's day (or a
// shorter month's last), and the part of the one after.
func monthsBetween(a, b time.Time) float64 {
	add := func(k int) time.Time {
		first := time.Date(a.Year(), a.Month()+time.Month(k), 1, 0, 0, 0, 0, a.Location())
		return time.Date(first.Year(), first.Month(), min(a.Day(), first.AddDate(0, 1, -1).Day()), 0, 0, 0, 0, a.Location())
	}
	k := (b.Year()-a.Year())*12 + int(b.Month()-a.Month())
	for k > 0 && add(k).After(b) {
		k--
	}
	base, next := add(k), add(k+1)
	return float64(k) + b.Sub(base).Hours()/next.Sub(base).Hours()
}

func later(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
