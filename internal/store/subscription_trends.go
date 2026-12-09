package store

import (
	"cmp"
	"context"
	"math"
	"slices"
	"time"
)

// How subscriptions moved over the months: what the running ones came to a
// month, and their prices changing. A subscription's price on a day comes
// from its renewals: each keeps what it cost just before (prev_amount, in
// its own currency), so the price on a day is what the first renewal after
// it found, or with none after, what it costs now. That takes in a price
// changed by hand, too, between two renewals.

// CostMonth is what the subscriptions running in a month came to a month,
// in the ledger's currency.
type CostMonth struct {
	Month   string  `json:"month"`
	Monthly float64 `json:"monthly"`
	Running int     `json:"running"` // how many were running
}

// PriceChange is a subscription's price going from one amount to another,
// in its currency, on the day of the renewal that changed it.
type PriceChange struct {
	SubscriptionID int64   `json:"subscription_id"`
	Name           string  `json:"name"`
	Date           string  `json:"date"`
	From           float64 `json:"from"`
	To             float64 `json:"to"`
	Currency       string  `json:"currency"`
}

// priceStep is a renewal in a subscription's price history: its day (when
// paid, or when due for one skipped), and what the subscription cost just
// before it, in cents of its currency.
type priceStep struct {
	date   string
	before int64
}

// priceSteps are each of a ledger's subscriptions' renewals, in order.
func (s *Store) priceSteps(ctx context.Context, ledgerID int64) (map[int64][]priceStep, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.subscription_id, CASE WHEN r.skipped THEN r.due_date ELSE r.date END, r.prev_amount
		FROM subscription_renewals r JOIN subscriptions s ON s.id = r.subscription_id
		WHERE s.ledger_id = ? AND r.extra_of IS NULL ORDER BY r.subscription_id, r.id`, ledgerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]priceStep{}
	for rows.Next() {
		var id int64
		var p priceStep
		if err := rows.Scan(&id, &p.date, &p.before); err != nil {
			return nil, err
		}
		out[id] = append(out[id], p)
	}
	return out, rows.Err()
}

// SubscriptionTrends are, for the n months up to month (YYYY-MM), oldest
// first, what the subscriptions running in each came to a month (a yearly
// one counts a twelfth), at the price each had at the month's end; and
// their price changes in those months, the latest first. subs are the
// ledger's, as ListSubscriptions gives them. convert gives an amount in a
// currency as the ledger's, at one rate for all the months, so a rate
// moving doesn't show as what they cost changing; an amount it can't is
// left out of the month's total, though still counted as running.
//
// A subscription runs from the day it was added, or its first renewal if
// that was before, until the day it was cancelled. The month of today (and
// any after) is as things stand: the running ones at what they cost now,
// what the subscription list's monthly total adds up.
func (s *Store) SubscriptionTrends(ctx context.Context, ledgerID int64, subs []Subscription, month string, n int, today time.Time, convert func(amount float64, currency string) (float64, bool)) ([]CostMonth, []PriceChange, error) {
	last, err := ParseMonth(month)
	if err != nil {
		return nil, nil, err
	}
	n = min(max(n, 1), 36)
	first := last.AddDate(0, 1-n, 0)
	steps, err := s.priceSteps(ctx, ledgerID)
	if err != nil {
		return nil, nil, err
	}
	current := today.Format(monthLayout)

	months := make([]CostMonth, 0, n)
	for m := first; !m.After(last); m = m.AddDate(0, 1, 0) {
		key := m.Format(monthLayout)
		end := m.AddDate(0, 1, -1).Format(dateLayout)
		cm := CostMonth{Month: key}
		var cents int64
		for _, sb := range subs {
			amount := sb.Amount
			if key >= current {
				if sb.EndedOn != "" {
					continue
				}
			} else {
				if runningSince(sb, steps[sb.ID]) > end || (sb.EndedOn != "" && sb.EndedOn <= end) {
					continue
				}
				amount = priceOn(sb, steps[sb.ID], end)
			}
			cm.Running++
			if v, ok := convert(MonthlyShare(amount, sb.Every, sb.Unit), sb.Currency); ok {
				cents += int64(math.Round(v * 100))
			}
		}
		cm.Monthly = fromCents(cents)
		months = append(months, cm)
	}

	from, to := first.Format(dateLayout), last.AddDate(0, 1, -1).Format(dateLayout)
	changes := []PriceChange{}
	for _, sb := range subs {
		st := steps[sb.ID]
		now, _ := toCents(sb.Amount)
		for i, p := range st {
			after := now
			if i+1 < len(st) {
				after = st[i+1].before
			}
			if after != p.before && p.date >= from && p.date <= to {
				changes = append(changes, PriceChange{SubscriptionID: sb.ID, Name: sb.Name, Date: p.date, From: fromCents(p.before), To: fromCents(after), Currency: sb.Currency})
			}
		}
	}
	slices.SortStableFunc(changes, func(a, b PriceChange) int {
		return cmp.Or(cmp.Compare(b.Date, a.Date), cmp.Compare(a.Name, b.Name))
	})
	return months, changes, nil
}

// runningSince is the day a subscription began: when it was added, or its
// first renewal, if that was before (one added with the renewals it had).
func runningSince(sb Subscription, st []priceStep) string {
	since := sb.CreatedAt
	if len(since) > 10 {
		since = since[:10]
	}
	for _, p := range st {
		if p.date != "" && p.date < since {
			since = p.date
		}
	}
	return since
}

// priceOn is what a subscription cost at the end of day: what the first
// renewal after it found, or with none after, what it costs now.
func priceOn(sb Subscription, st []priceStep, day string) float64 {
	for _, p := range st {
		if p.date > day {
			return fromCents(p.before)
		}
	}
	return sb.Amount
}

// SpendingShare is what a ledger's entries in a month (YYYY-MM) came to,
// as its statistics count it, and what of it the entries its subscriptions'
// renewals added came to: as they now are, so a refund taken off one (part
// of it paid back) is off it here too. Renewals paid from a balance add no
// entry, so aren't in either.
func (s *Store) SpendingShare(ctx context.Context, ledgerID int64, month string) (spending, subscriptions float64, err error) {
	from, to, err := MonthRange(month)
	if err != nil {
		return 0, 0, err
	}
	var all, subs int64
	err = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(e.amount), 0),
			COALESCE(SUM(CASE WHEN e.id IN (SELECT r.entry_id FROM subscription_renewals r JOIN subscriptions s ON s.id = r.subscription_id
				WHERE s.ledger_id = ? AND r.entry_id IS NOT NULL) THEN e.amount ELSE 0 END), 0)
		FROM entries e WHERE e.ledger_id = ? AND e.date BETWEEN ? AND ?`, ledgerID, ledgerID, from, to).Scan(&all, &subs)
	return fromCents(all), fromCents(subs), err
}

// AheadMonth is what a ledger's subscriptions are expected to renew for in
// a month, in the ledger's currency, and which.
type AheadMonth struct {
	Month string  `json:"month"`
	Total float64 `json:"total"`
	Count int     `json:"count"`
	// Names are those renewing in it, the most first.
	Names []string `json:"names"`
}

// RenewalsAhead are what the running subscriptions are expected to renew for
// in each of the n months from today's, at what they cost now: each from its
// next renewal on, as Paylist works out the ones after. One waiting to be
// confirmed from before counts in today's month. convert gives an amount in
// a currency as the ledger's; one it can't is counted, but left out of the
// total.
func RenewalsAhead(subs []Subscription, today time.Time, n int, convert func(amount float64, currency string) (float64, bool)) []AheadMonth {
	n = min(max(n, 1), 36)
	start := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, n, -1)
	type hit struct {
		name  string
		cents int64
	}
	byMonth := map[string][]hit{}
	for _, sb := range subs {
		if sb.EndedOn != "" {
			continue
		}
		d, err := ParseDate(sb.NextDate)
		if err != nil {
			continue
		}
		var cents int64
		if v, ok := convert(sb.Amount, sb.Currency); ok {
			cents = int64(math.Round(v * 100))
		}
		for first := true; !d.After(end); first = false {
			switch {
			case !d.Before(start):
				key := d.Format(monthLayout)
				byMonth[key] = append(byMonth[key], hit{sb.Name, cents})
			case first:
				// Waiting since before this month: it's to be paid in it.
				key := start.Format(monthLayout)
				byMonth[key] = append(byMonth[key], hit{sb.Name, cents})
			}
			d = NextRenewal(d, sb.Every, sb.Unit, sb.Anchor)
		}
	}
	out := make([]AheadMonth, 0, n)
	for m := start; !m.After(end); m = m.AddDate(0, 1, 0) {
		key := m.Format(monthLayout)
		hits := byMonth[key]
		// The most first; a name renewing twice in it (weekly) once, at what it all comes to.
		sum := map[string]int64{}
		var total int64
		for _, h := range hits {
			sum[h.name] += h.cents
			total += h.cents
		}
		names := make([]string, 0, len(sum))
		for name := range sum {
			names = append(names, name)
		}
		slices.SortFunc(names, func(a, b string) int { return cmp.Or(cmp.Compare(sum[b], sum[a]), cmp.Compare(a, b)) })
		out = append(out, AheadMonth{Month: key, Total: fromCents(total), Count: len(hits), Names: names})
	}
	return out
}
