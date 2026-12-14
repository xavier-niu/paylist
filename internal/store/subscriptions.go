package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// A subscription is something paid for again and again: every so many days,
// weeks, months or years. Paylist keeps when it renews next, and when that
// comes, asks for it to be confirmed rather than adding it by itself: the
// charge may come a day or two late, cost more, or not come at all. A
// confirmed renewal adds an entry to the ledger, unless it was paid from a
// balance (an app store's, a wallet's) whose top-up is the entry already.

const (
	UnitDay   = "day"
	UnitWeek  = "week"
	UnitMonth = "month"
	UnitYear  = "year"

	maxSubscriptions = 500
	maxNote          = 500
	maxEvery         = 366
)

// Units are the ways a subscription can repeat.
var Units = []string{UnitDay, UnitWeek, UnitMonth, UnitYear}

var (
	ErrEnded          = errors.New("this subscription was cancelled; resume it first")
	ErrNothingToUndo  = errors.New("this subscription has no renewal to undo")
	ErrNotLatest      = errors.New("a later renewal was recorded since; only the latest can be taken back")
	errSubscriptionNo = fmt.Errorf("a ledger can have up to %d subscriptions", maxSubscriptions)
	errUnit           = fmt.Errorf("a subscription repeats every day, week, month or year (unit: %s)", strings.Join(Units, ", "))
	errEvery          = fmt.Errorf("a subscription repeats every 1 to %d days, weeks, months or years", maxEvery)
)

// Subscription is one subscription. Amount is in Currency, its own (often
// the ledger's). Anchor is the day of the month it renews on, for one that
// repeats by months or years: a month without that day, it renews on its
// last day, and on the anchor day again after.
type Subscription struct {
	ID       int64   `json:"id"`
	Name     string  `json:"name"`
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
	Type     string  `json:"type"`
	Card     string  `json:"card"`
	Every    int     `json:"every"`
	Unit     string  `json:"unit"`
	Anchor   int     `json:"anchor_day,omitempty"`
	NextDate string  `json:"next_date"` // when it renews next, YYYY-MM-DD
	// StartedOn is when it started (was first paid), as the user said; ""
	// when not known.
	StartedOn string `json:"started_on,omitempty"`
	// InLedger says whether a renewal adds an entry by default: off for one
	// paid from a balance.
	InLedger  bool   `json:"in_ledger"`
	Note      string `json:"note,omitempty"`
	EndedOn   string `json:"ended_on,omitempty"` // cancelled on this day; "" while it runs
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`

	// Worked out, not kept.
	Due       bool    `json:"due"`                 // the next renewal has come (by today) and waits to be confirmed
	Following string  `json:"following,omitempty"` // the renewal after the next, as Paylist works it out
	Renewals  int     `json:"renewals"`            // how many have been confirmed
	Paid      float64 `json:"paid"`                // what they came to, in the ledger's currency
	LastPaid  string  `json:"last_paid,omitempty"` // the date of the latest
}

// SubscriptionInput is a new subscription, or what to change of one (nil:
// unchanged). A new NextDate sets the anchor day to its day.
type SubscriptionInput struct {
	Name     *string  `json:"name"`
	Amount   *float64 `json:"amount"`
	Currency *string  `json:"currency"`
	Type     *string  `json:"type"`
	Card     *string  `json:"card"`
	Every    *int     `json:"every"`
	Unit     *string  `json:"unit"`
	NextDate *string  `json:"next_date"`
	// StartedOn is the day it started (paid first), kept; "" when not known.
	// A new one given it without NextDate renews on that day of the month:
	// still in its first cycle, the day it started waits to be confirmed as
	// its first payment; else it renews next on the first such day from today.
	StartedOn *string `json:"started_on"`
	InLedger  *bool   `json:"in_ledger"`
	Note      *string `json:"note"`
	// EndedOn cancels it on that day; "" resumes it.
	EndedOn *string `json:"ended_on"`
}

// Renewal is one renewal of a subscription: confirmed, with what was paid in
// the ledger's currency (and in another, when it was) and the entry it added
// (none when paid from a balance, or since deleted), or skipped.
type Renewal struct {
	ID             int64    `json:"id"`
	SubscriptionID int64    `json:"subscription_id"`
	DueDate        string   `json:"due_date"`       // when it was expected
	Date           string   `json:"date,omitempty"` // when it was paid
	Amount         *float64 `json:"amount,omitempty"`
	OrigAmount     *float64 `json:"orig_amount,omitempty"`
	OrigCurrency   string   `json:"orig_currency,omitempty"`
	EntryID        *int64   `json:"entry_id,omitempty"`
	Skipped        bool     `json:"skipped,omitempty"`
	Note           string   `json:"note,omitempty"`
	// Refunded is what was paid back of it, in part: Amount (and its
	// entry's) is what's left. Refunded in full, it goes with its entry.
	Refunded *float64 `json:"refunded,omitempty"`
	// ExtraOf is set on an extra cost of a renewal, paid another way than
	// it: the renewal's id. No renewal itself: it moves nothing along.
	ExtraOf   *int64 `json:"extra_of,omitempty"`
	CreatedAt string `json:"created_at"`
}

// RenewInput confirms a subscription's next renewal, or skips it.
type RenewInput struct {
	Skip bool `json:"skip"`
	// Date is when it was paid: the day it was due when nil.
	Date *string `json:"date"`
	// Amount is what was paid in the ledger's currency; with a subscription
	// in it, its amount when nil. OrigAmount and OrigCurrency are what it was
	// in another currency, when it was.
	Amount       *float64 `json:"amount"`
	OrigAmount   *float64 `json:"orig_amount"`
	OrigCurrency *string  `json:"orig_currency"`
	// InLedger says whether it adds an entry: the subscription's setting when nil.
	InLedger *bool `json:"in_ledger"`
	// Type and Card are the entry's: the subscription's when nil.
	Type *string `json:"type"`
	Card *string `json:"card"`
	// NextDate is when it renews next: the renewal after the one confirmed,
	// as Paylist works it out, when nil.
	NextDate *string `json:"next_date"`
	// CycleStart is when the cycle it pays for really started, when that
	// wasn't the day it was due: it renews next a cycle after it, on its day
	// of the month from then on. Not with NextDate.
	CycleStart *string `json:"cycle_start"`
}

// NextRenewal is when a subscription renewing on d renews after: every days,
// weeks, months or years later. By months or years, it's on the anchor day,
// or the month's last day when the month is shorter.
func NextRenewal(d time.Time, every int, unit string, anchor int) time.Time {
	every = max(every, 1)
	switch unit {
	case UnitDay:
		return d.AddDate(0, 0, every)
	case UnitWeek:
		return d.AddDate(0, 0, 7*every)
	}
	months := every
	if unit == UnitYear {
		months = 12 * every
	}
	if anchor <= 0 {
		anchor = d.Day()
	}
	first := time.Date(d.Year(), d.Month()+time.Month(months), 1, 0, 0, 0, 0, d.Location())
	last := first.AddDate(0, 1, -1).Day()
	return time.Date(first.Year(), first.Month(), min(anchor, last), 0, 0, 0, 0, d.Location())
}

// MonthlyShare is what an amount paid every so often comes to a month.
func MonthlyShare(amount float64, every int, unit string) float64 {
	every = max(every, 1)
	var perMonth float64
	switch unit {
	case UnitDay:
		perMonth = 365.25 / 12
	case UnitWeek:
		perMonth = 365.25 / 7 / 12
	case UnitYear:
		perMonth = 1.0 / 12
	default:
		perMonth = 1
	}
	return roundCents(amount * perMonth / float64(every))
}

const subscriptionCols = `s.id, s.name, s.amount, s.currency, s.type, s.card, s.every, s.unit, s.anchor, s.next_date, s.started_on, s.in_ledger, s.note, s.ended_on, s.created_at, s.updated_at,
	(SELECT COUNT(*) FROM subscription_renewals r WHERE r.subscription_id = s.id AND NOT r.skipped AND r.extra_of IS NULL),
	(SELECT COALESCE(SUM(r.amount), 0) FROM subscription_renewals r WHERE r.subscription_id = s.id AND NOT r.skipped),
	(SELECT COALESCE(MAX(r.date), '') FROM subscription_renewals r WHERE r.subscription_id = s.id AND NOT r.skipped AND r.extra_of IS NULL)`

func scanSubscription(row interface{ Scan(...any) error }) (*Subscription, error) {
	var sb Subscription
	var cents, paid int64
	if err := row.Scan(&sb.ID, &sb.Name, &cents, &sb.Currency, &sb.Type, &sb.Card, &sb.Every, &sb.Unit, &sb.Anchor, &sb.NextDate, &sb.StartedOn, &sb.InLedger,
		&sb.Note, &sb.EndedOn, &sb.CreatedAt, &sb.UpdatedAt, &sb.Renewals, &paid, &sb.LastPaid); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	sb.Amount = fromCents(cents)
	sb.Paid = fromCents(paid)
	if sb.Unit != UnitMonth && sb.Unit != UnitYear {
		sb.Anchor = 0
	}
	if next, err := ParseDate(sb.NextDate); err == nil {
		sb.Following = NextRenewal(next, sb.Every, sb.Unit, sb.Anchor).Format(dateLayout)
	}
	return &sb, nil
}

// fill works out what isn't kept: whether it's due by today.
func (sb *Subscription) fill(today time.Time) {
	sb.Due = sb.EndedOn == "" && sb.NextDate <= today.Format(dateLayout)
}

func (s *Store) getSubscription(ctx context.Context, q querier, ledgerID, id int64) (*Subscription, error) {
	return scanSubscription(q.QueryRowContext(ctx, `SELECT `+subscriptionCols+` FROM subscriptions s WHERE s.ledger_id = ? AND s.id = ?`, ledgerID, id))
}

// GetSubscription is one of a ledger's subscriptions, as it stands today.
func (s *Store) GetSubscription(ctx context.Context, ledgerID, id int64, today time.Time) (*Subscription, error) {
	sb, err := s.getSubscription(ctx, s.db, ledgerID, id)
	if err != nil {
		return nil, err
	}
	sb.fill(today)
	return sb, nil
}

// ListSubscriptions is a ledger's subscriptions as they stand today: those
// due first, then the others running, by when they renew next, then those
// cancelled, the latest first.
func (s *Store) ListSubscriptions(ctx context.Context, ledgerID int64, today time.Time) ([]Subscription, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+subscriptionCols+` FROM subscriptions s WHERE s.ledger_id = ?
		ORDER BY s.ended_on <> '', s.ended_on DESC, s.next_date, lower(s.name), s.id`, ledgerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Subscription{}
	for rows.Next() {
		sb, err := scanSubscription(rows)
		if err != nil {
			return nil, err
		}
		sb.fill(today)
		out = append(out, *sb)
	}
	return out, rows.Err()
}

func cleanUnit(u string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(u)) {
	case "day", "days", "daily":
		return UnitDay, nil
	case "week", "weeks", "weekly":
		return UnitWeek, nil
	case "month", "months", "monthly":
		return UnitMonth, nil
	case "year", "years", "yearly", "annual", "annually":
		return UnitYear, nil
	}
	return "", errUnit
}

// cleanSubscription makes sb from was (a new one when nil) and in.
func (s *Store) cleanSubscription(ctx context.Context, tx *sql.Tx, ledgerID int64, was *Subscription, in SubscriptionInput, today time.Time) (Subscription, error) {
	var sb Subscription
	if was != nil {
		sb = *was
	} else {
		sb = Subscription{Every: 1, Unit: UnitMonth, InLedger: true}
		if in.Name == nil || in.Amount == nil || (in.NextDate == nil && (in.StartedOn == nil || strings.TrimSpace(*in.StartedOn) == "")) {
			return sb, errors.New("a subscription needs a name, an amount and the date it started or renews next")
		}
		if err := tx.QueryRowContext(ctx, `SELECT currency FROM ledgers WHERE id = ?`, ledgerID).Scan(&sb.Currency); err != nil {
			return sb, err
		}
	}
	var err error
	if in.Name != nil {
		if sb.Name, err = cleanEntryName(*in.Name); err != nil {
			return sb, errors.New("a subscription needs a name of up to 200 characters")
		}
	}
	if in.Amount != nil {
		cents, err := toCents(*in.Amount)
		if err != nil {
			return sb, err
		}
		if cents < 0 {
			return sb, errors.New("a subscription's amount can't be below zero")
		}
		sb.Amount = fromCents(cents)
	}
	if in.Currency != nil && strings.TrimSpace(*in.Currency) != "" {
		if sb.Currency, err = cleanCurrency(*in.Currency); err != nil {
			return sb, err
		}
	}
	if in.Unit != nil {
		if sb.Unit, err = cleanUnit(*in.Unit); err != nil {
			return sb, err
		}
	}
	if in.Every != nil {
		sb.Every = *in.Every
	}
	if sb.Every < 1 || sb.Every > maxEvery {
		return sb, errEvery
	}
	if in.StartedOn != nil {
		sb.StartedOn = ""
		if strings.TrimSpace(*in.StartedOn) != "" {
			start, err := ParseDate(*in.StartedOn)
			if err != nil {
				return sb, err
			}
			from, _ := ParseDate(today.Format(dateLayout))
			if start.After(from) {
				return sb, errors.New("a subscription can't have started after today")
			}
			sb.StartedOn = start.Format(dateLayout)
			// A new one without the date it renews next: worked out from when it started.
			// Still in its first cycle, the day it started is its first payment, which
			// the app and MCP then record as paid (server.payFirst); else, the first
			// renewal from today.
			if was == nil && in.NextDate == nil {
				next := NextRenewal(start, sb.Every, sb.Unit, start.Day())
				if next.After(from) {
					next = start
				}
				for next.After(start) && next.Before(from) {
					next = NextRenewal(next, sb.Every, sb.Unit, start.Day())
				}
				sb.NextDate, sb.Anchor = next.Format(dateLayout), start.Day()
			}
		}
	}
	if in.NextDate != nil {
		d, err := ParseDate(*in.NextDate)
		if err != nil {
			return sb, err
		}
		if sb.NextDate != d.Format(dateLayout) {
			sb.NextDate = d.Format(dateLayout)
			sb.Anchor = d.Day()
		}
	}
	if sb.Anchor == 0 {
		if d, err := ParseDate(sb.NextDate); err == nil {
			sb.Anchor = d.Day()
		}
	}
	if in.InLedger != nil {
		sb.InLedger = *in.InLedger
	}
	if in.Note != nil {
		sb.Note = strings.TrimSpace(*in.Note)
		if utf8.RuneCountInString(sb.Note) > maxNote {
			return sb, fmt.Errorf("a note is up to %d characters", maxNote)
		}
	}
	if in.EndedOn != nil {
		sb.EndedOn = ""
		if strings.TrimSpace(*in.EndedOn) != "" {
			d, err := ParseDate(*in.EndedOn)
			if err != nil {
				return sb, err
			}
			sb.EndedOn = d.Format(dateLayout)
		}
	}
	if in.Type != nil {
		if sb.Type, err = s.ensureOption(ctx, tx, ledgerID, KindType, *in.Type, ""); err != nil {
			return sb, err
		}
	}
	if in.Card != nil {
		if sb.Card, err = s.ensureOption(ctx, tx, ledgerID, KindCard, *in.Card, ""); err != nil {
			return sb, err
		}
	}
	return sb, nil
}

// CreateSubscription adds a subscription to a ledger. Its currency is the
// ledger's unless given; a type or card that isn't an option yet becomes one.
func (s *Store) CreateSubscription(ctx context.Context, ledgerID int64, in SubscriptionInput, today time.Time) (*Subscription, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM subscriptions WHERE ledger_id = ?`, ledgerID).Scan(&n); err != nil {
		return nil, err
	}
	if n >= maxSubscriptions {
		return nil, errSubscriptionNo
	}
	sb, err := s.cleanSubscription(ctx, tx, ledgerID, nil, in, today)
	if err != nil {
		return nil, err
	}
	cents, _ := toCents(sb.Amount)
	ts := now()
	res, err := tx.ExecContext(ctx, `INSERT INTO subscriptions (ledger_id, name, amount, currency, type, card, every, unit, anchor, next_date, started_on, in_ledger, note, ended_on, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ledgerID, sb.Name, cents, sb.Currency, sb.Type, sb.Card, sb.Every, sb.Unit, sb.Anchor, sb.NextDate, sb.StartedOn, sb.InLedger, sb.Note, sb.EndedOn, ts, ts)
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	// Created with: what it costs, how often, and when it renews next.
	c := change{}
	c.add("amount", nil, roundCents(sb.Amount))
	c.add("currency", nil, sb.Currency)
	c.add("every", nil, sb.Every)
	c.add("unit", nil, sb.Unit)
	c.add("next_date", nil, sb.NextDate)
	if sb.StartedOn != "" {
		c.add("started_on", nil, sb.StartedOn)
	}
	if err := logSubscription(ctx, tx, id, SubscriptionCreated, c); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetSubscription(ctx, ledgerID, id, today)
}

// UpdateSubscription changes the given fields of a subscription.
func (s *Store) UpdateSubscription(ctx context.Context, ledgerID, id int64, in SubscriptionInput, today time.Time) (*Subscription, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	was, err := s.getSubscription(ctx, tx, ledgerID, id)
	if err != nil {
		return nil, err
	}
	sb, err := s.cleanSubscription(ctx, tx, ledgerID, was, in, today)
	if err != nil {
		return nil, err
	}
	cents, _ := toCents(sb.Amount)
	if _, err := tx.ExecContext(ctx, `UPDATE subscriptions SET name = ?, amount = ?, currency = ?, type = ?, card = ?, every = ?, unit = ?, anchor = ?,
		next_date = ?, started_on = ?, in_ledger = ?, note = ?, ended_on = ?, updated_at = ? WHERE ledger_id = ? AND id = ?`,
		sb.Name, cents, sb.Currency, sb.Type, sb.Card, sb.Every, sb.Unit, sb.Anchor, sb.NextDate, sb.StartedOn, sb.InLedger, sb.Note, sb.EndedOn, now(), ledgerID, id); err != nil {
		return nil, err
	}
	// Cancelled or resumed (with what else changed with it), or only changed.
	action := SubscriptionChanged
	switch {
	case was.EndedOn == "" && sb.EndedOn != "":
		action = SubscriptionCancelled
	case was.EndedOn != "" && sb.EndedOn == "":
		action = SubscriptionResumed
	}
	if err := logSubscription(ctx, tx, id, action, subscriptionChanges(was, &sb)); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetSubscription(ctx, ledgerID, id, today)
}

// DeleteSubscription deletes a subscription and the record of its renewals;
// the entries they added stay in the ledger.
func (s *Store) DeleteSubscription(ctx context.Context, ledgerID, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM subscriptions WHERE ledger_id = ? AND id = ?`, ledgerID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

const renewalCols = `r.id, r.subscription_id, r.due_date, r.date, r.amount, r.orig_amount, r.orig_currency, r.entry_id, r.skipped, r.note, r.refunded, r.extra_of, r.created_at`

func scanRenewal(row interface{ Scan(...any) error }) (*Renewal, error) {
	var rn Renewal
	var amount, orig, entry, extraOf sql.NullInt64
	var back int64
	if err := row.Scan(&rn.ID, &rn.SubscriptionID, &rn.DueDate, &rn.Date, &amount, &orig, &rn.OrigCurrency, &entry, &rn.Skipped, &rn.Note, &back, &extraOf, &rn.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if amount.Valid {
		v := fromCents(amount.Int64)
		rn.Amount = &v
	}
	if orig.Valid && rn.OrigCurrency != "" {
		v := fromCents(orig.Int64)
		rn.OrigAmount = &v
	} else {
		rn.OrigCurrency = ""
	}
	if entry.Valid {
		rn.EntryID = &entry.Int64
	}
	if back > 0 {
		v := roundCents(fromCents(back))
		rn.Refunded = &v
	}
	if extraOf.Valid {
		rn.ExtraOf = &extraOf.Int64
	}
	return &rn, nil
}

// Renewals is a subscription's renewals, the latest first.
func (s *Store) Renewals(ctx context.Context, ledgerID, subscriptionID int64) ([]Renewal, error) {
	if _, err := s.getSubscription(ctx, s.db, ledgerID, subscriptionID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+renewalCols+` FROM subscription_renewals r WHERE r.subscription_id = ? ORDER BY r.id DESC`, subscriptionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Renewal{}
	for rows.Next() {
		rn, err := scanRenewal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *rn)
	}
	return out, rows.Err()
}

// Renew confirms a subscription's next renewal as paid (adding an entry for
// it, unless it was paid from a balance), or skips it; either way, it then
// renews next on in.NextDate, or the date after as Paylist works it out.
// What was paid becomes the subscription's amount, as what the next renewal
// will likely cost. It may be confirmed before it's due, paid early.
func (s *Store) Renew(ctx context.Context, ledgerID, id int64, in RenewInput, today time.Time) (*Renewal, *Subscription, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	sb, err := s.getSubscription(ctx, tx, ledgerID, id)
	if err != nil {
		return nil, nil, err
	}
	if sb.EndedOn != "" {
		return nil, nil, ErrEnded
	}
	due, err := ParseDate(sb.NextDate)
	if err != nil {
		return nil, nil, err
	}
	next := NextRenewal(due, sb.Every, sb.Unit, sb.Anchor)
	anchor := sb.Anchor
	if in.CycleStart != nil && strings.TrimSpace(*in.CycleStart) != "" {
		if in.NextDate != nil && strings.TrimSpace(*in.NextDate) != "" {
			return nil, nil, errors.New("say when its cycle started, or when it renews next: not both")
		}
		start, err := ParseDate(*in.CycleStart)
		if err != nil {
			return nil, nil, err
		}
		// Started the day it was due: as it was. Another day: a cycle on from it, on its day from now on.
		if !start.Equal(due) {
			d := NextRenewal(start, sb.Every, sb.Unit, start.Day()).Format(dateLayout)
			in.NextDate = &d
		}
	}
	if in.NextDate != nil && strings.TrimSpace(*in.NextDate) != "" {
		d, err := ParseDate(*in.NextDate)
		if err != nil {
			return nil, nil, err
		}
		if !d.After(due) {
			return nil, nil, fmt.Errorf("it renews next after %s, the renewal confirmed", sb.NextDate)
		}
		if !d.Equal(next) {
			next, anchor = d, d.Day()
		}
	}
	subCents, _ := toCents(sb.Amount)
	ts := now()
	var renewalID int64
	if in.Skip {
		res, err := tx.ExecContext(ctx, `INSERT INTO subscription_renewals (subscription_id, due_date, skipped, prev_amount, prev_anchor, created_at) VALUES (?, ?, 1, ?, ?, ?)`,
			id, sb.NextDate, subCents, sb.Anchor, ts)
		if err != nil {
			return nil, nil, err
		}
		renewalID, _ = res.LastInsertId()
	} else {
		date := sb.NextDate
		if in.Date != nil && strings.TrimSpace(*in.Date) != "" {
			d, err := ParseDate(*in.Date)
			if err != nil {
				return nil, nil, err
			}
			date = d.Format(dateLayout)
		}
		var ledgerCur string
		if err := tx.QueryRowContext(ctx, `SELECT currency FROM ledgers WHERE id = ?`, ledgerID).Scan(&ledgerCur); err != nil {
			return nil, nil, err
		}
		orig, origCur, err := origFields(in.OrigAmount, in.OrigCurrency)
		if err != nil {
			return nil, nil, err
		}
		var cents int64
		switch {
		case in.Amount != nil:
			if cents, err = toCents(*in.Amount); err != nil {
				return nil, nil, err
			}
			if cents < 0 {
				return nil, nil, errors.New("a renewal's amount can't be below zero")
			}
		case sb.Currency == ledgerCur:
			cents = subCents
		default:
			return nil, nil, fmt.Errorf("say what the %s %s came to in %s", fmt.Sprintf("%.2f", sb.Amount), sb.Currency, ledgerCur)
		}
		// What was paid, in the subscription's currency, is what it now costs.
		price := subCents
		switch {
		case sb.Currency == ledgerCur:
			price = cents
		case origCur == sb.Currency:
			price = orig.Int64
		}
		if price < 0 {
			return nil, nil, errors.New("a renewal's amount can't be below zero")
		}
		inLedger := sb.InLedger
		if in.InLedger != nil {
			inLedger = *in.InLedger
		}
		var entry sql.NullInt64
		if inLedger {
			typ, card := sb.Type, sb.Card
			if in.Type != nil {
				typ = *in.Type
			}
			if in.Card != nil {
				card = *in.Card
			}
			amount := fromCents(cents)
			ein := EntryInput{Name: &sb.Name, Amount: &amount, Date: &date, Type: &typ, Card: &card}
			if origCur != "" {
				o := fromCents(orig.Int64)
				ein.OrigAmount, ein.OrigCurrency = &o, &origCur
			}
			eid, err := s.insertEntry(ctx, tx, ledgerID, ein)
			if err != nil {
				return nil, nil, err
			}
			entry = sql.NullInt64{Int64: eid, Valid: true}
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO subscription_renewals (subscription_id, due_date, date, amount, orig_amount, orig_currency, entry_id, prev_amount, prev_anchor, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, id, sb.NextDate, date, cents, orig, origCur, entry, subCents, sb.Anchor, ts)
		if err != nil {
			return nil, nil, err
		}
		renewalID, _ = res.LastInsertId()
		subCents = price
	}
	if _, err := tx.ExecContext(ctx, `UPDATE subscriptions SET next_date = ?, anchor = ?, amount = ?, updated_at = ? WHERE id = ?`,
		next.Format(dateLayout), anchor, subCents, ts, id); err != nil {
		return nil, nil, err
	}
	rn, err := scanRenewal(tx.QueryRowContext(ctx, `SELECT `+renewalCols+` FROM subscription_renewals r WHERE r.id = ?`, renewalID))
	if err != nil {
		return nil, nil, err
	}
	// The renewal: due when, paid when and how much (or skipped); when it
	// renews next, and what it costs from then on, should that have changed.
	c := change{}
	c.add("due_date", nil, rn.DueDate)
	renewalChange(c, rn)
	c.add("next_date", sb.NextDate, next.Format(dateLayout))
	c.add("amount", roundCents(sb.Amount), roundCents(fromCents(subCents)))
	action := SubscriptionRenewed
	if in.Skip {
		action = SubscriptionSkipped
	}
	if err := logSubscription(ctx, tx, id, action, c); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	out, err := s.GetSubscription(ctx, ledgerID, id, today)
	return rn, out, err
}

// UndoRenewal takes back a subscription's latest renewal, confirmed or
// skipped: the entry it added is deleted, and the subscription renews next
// when it did before, at the amount it had. With only (a renewal's id), it
// takes back that one, if it's still the latest.
func (s *Store) UndoRenewal(ctx context.Context, ledgerID, id, only int64, today time.Time) (*Renewal, *Subscription, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	was, err := s.getSubscription(ctx, tx, ledgerID, id)
	if err != nil {
		return nil, nil, err
	}
	// An extra cost, by its id: removed by itself (its entry with it), the renewals as they are.
	if only != 0 {
		var extra bool
		err := tx.QueryRowContext(ctx, `SELECT extra_of IS NOT NULL FROM subscription_renewals WHERE subscription_id = ? AND id = ?`, id, only).Scan(&extra)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, nil, err
		}
		if extra {
			rn, err := scanRenewal(tx.QueryRowContext(ctx, `SELECT `+renewalCols+` FROM subscription_renewals r WHERE r.id = ?`, only))
			if err != nil {
				return nil, nil, err
			}
			if rn.EntryID != nil {
				if _, err := tx.ExecContext(ctx, `DELETE FROM entries WHERE ledger_id = ? AND id = ?`, ledgerID, *rn.EntryID); err != nil {
					return nil, nil, err
				}
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM subscription_renewals WHERE id = ?`, rn.ID); err != nil {
				return nil, nil, err
			}
			c := change{}
			c.add("due_date", nil, rn.DueDate)
			renewalChange(c, rn)
			if err := logSubscription(ctx, tx, id, SubscriptionExtraRemoved, c); err != nil {
				return nil, nil, err
			}
			if err := tx.Commit(); err != nil {
				return nil, nil, err
			}
			sb, err := s.GetSubscription(ctx, ledgerID, id, today)
			return rn, sb, err
		}
	}
	var latest, prevAmount int64
	var prevAnchor int
	if err := tx.QueryRowContext(ctx, `SELECT id, prev_amount, prev_anchor FROM subscription_renewals WHERE subscription_id = ? AND extra_of IS NULL ORDER BY id DESC LIMIT 1`, id).
		Scan(&latest, &prevAmount, &prevAnchor); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrNothingToUndo
		}
		return nil, nil, err
	}
	if only != 0 && latest != only {
		return nil, nil, ErrNotLatest
	}
	rn, err := scanRenewal(tx.QueryRowContext(ctx, `SELECT `+renewalCols+` FROM subscription_renewals r WHERE r.id = ?`, latest))
	if err != nil {
		return nil, nil, err
	}
	if rn.EntryID != nil {
		if _, err := tx.ExecContext(ctx, `DELETE FROM entries WHERE ledger_id = ? AND id = ?`, ledgerID, *rn.EntryID); err != nil {
			return nil, nil, err
		}
	}
	// Its extra costs go with it, and their entries.
	if _, err := tx.ExecContext(ctx, `DELETE FROM entries WHERE ledger_id = ? AND id IN (SELECT entry_id FROM subscription_renewals WHERE subscription_id = ? AND extra_of = ?)`, ledgerID, id, rn.ID); err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM subscription_renewals WHERE subscription_id = ? AND (id = ? OR extra_of = ?)`, id, rn.ID, rn.ID); err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE subscriptions SET next_date = ?, anchor = ?, amount = ?, updated_at = ? WHERE id = ?`,
		rn.DueDate, prevAnchor, prevAmount, now(), id); err != nil {
		return nil, nil, err
	}
	// The renewal taken back (its entry with it): due again on its day, at what it cost before.
	c := change{}
	c.add("due_date", nil, rn.DueDate)
	renewalChange(c, rn)
	c.add("next_date", was.NextDate, rn.DueDate)
	c.add("amount", roundCents(was.Amount), roundCents(fromCents(prevAmount)))
	if rn.Skipped {
		c["skipped"] = []any{true, nil}
	}
	if err := logSubscription(ctx, tx, id, SubscriptionUndone, c); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	sb, err := s.GetSubscription(ctx, ledgerID, id, today)
	return rn, sb, err
}

// MonthRenewal is a subscription's renewal in a month: confirmed (paid) or
// skipped, or still to come: due (its day has come, and it waits to be
// confirmed) or upcoming. Amount is in the ledger's currency for one paid;
// for one to come, in Currency, the subscription's.
type MonthRenewal struct {
	SubscriptionID int64    `json:"subscription_id"`
	Name           string   `json:"name"`
	Type           string   `json:"type"`
	Card           string   `json:"card"`
	Date           string   `json:"date"`
	Status         string   `json:"status"` // paid, skipped, due or upcoming
	Amount         float64  `json:"amount"`
	Currency       string   `json:"currency,omitempty"` // for one to come: the subscription's
	OrigAmount     *float64 `json:"orig_amount,omitempty"`
	OrigCurrency   string   `json:"orig_currency,omitempty"`
	InLedger       bool     `json:"in_ledger"` // paid: it added an entry; to come: it will
}

// MonthRenewals are a ledger's renewals in a month (YYYY-MM), by date: those
// confirmed or skipped, and those still to come, from each running
// subscription's next renewal on.
func (s *Store) MonthRenewals(ctx context.Context, ledgerID int64, month string, today time.Time) ([]MonthRenewal, error) {
	from, to, err := MonthRange(month)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT s.id, s.name, s.type, s.card, CASE WHEN r.skipped THEN r.due_date ELSE r.date END, r.skipped,
			COALESCE(r.amount, 0), r.orig_amount, r.orig_currency, r.entry_id IS NOT NULL
		FROM subscription_renewals r JOIN subscriptions s ON s.id = r.subscription_id
		WHERE s.ledger_id = ? AND CASE WHEN r.skipped THEN r.due_date ELSE r.date END BETWEEN ? AND ?`, ledgerID, from, to)
	if err != nil {
		return nil, err
	}
	out := []MonthRenewal{}
	for rows.Next() {
		var m MonthRenewal
		var skipped bool
		var cents int64
		var orig sql.NullInt64
		if err := rows.Scan(&m.SubscriptionID, &m.Name, &m.Type, &m.Card, &m.Date, &skipped, &cents, &orig, &m.OrigCurrency, &m.InLedger); err != nil {
			rows.Close()
			return nil, err
		}
		m.Status, m.Amount = "paid", fromCents(cents)
		if skipped {
			m.Status, m.InLedger = "skipped", false
		}
		if orig.Valid && m.OrigCurrency != "" {
			v := fromCents(orig.Int64)
			m.OrigAmount = &v
		} else {
			m.OrigCurrency = ""
		}
		out = append(out, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	subs, err := s.ListSubscriptions(ctx, ledgerID, today)
	if err != nil {
		return nil, err
	}
	todayS := today.Format(dateLayout)
	for _, sb := range subs {
		if sb.EndedOn != "" {
			continue
		}
		d, err := ParseDate(sb.NextDate)
		if err != nil {
			continue
		}
		for i := 0; i < 400 && d.Format(dateLayout) <= to; i++ {
			if ds := d.Format(dateLayout); ds >= from {
				st := "upcoming"
				if ds <= todayS {
					st = "due"
				}
				out = append(out, MonthRenewal{SubscriptionID: sb.ID, Name: sb.Name, Type: sb.Type, Card: sb.Card, Date: ds, Status: st,
					Amount: sb.Amount, Currency: sb.Currency, InLedger: sb.InLedger})
			}
			d = NextRenewal(d, sb.Every, sb.Unit, sb.Anchor)
		}
	}
	slices.SortStableFunc(out, func(a, b MonthRenewal) int {
		return strings.Compare(a.Date, b.Date)
	})
	return out, nil
}

// RenewalMonths are what a ledger's confirmed renewals came to in each of the
// n months up to month (YYYY-MM), oldest first, in the ledger's currency.
func (s *Store) RenewalMonths(ctx context.Context, ledgerID int64, month string, n int) ([]MonthTotal, error) {
	last, err := ParseMonth(month)
	if err != nil {
		return nil, err
	}
	n = min(max(n, 1), 36)
	first := last.AddDate(0, 1-n, 0)
	rows, err := s.db.QueryContext(ctx, `SELECT substr(r.date, 1, 7), SUM(r.amount), SUM(r.extra_of IS NULL)
		FROM subscription_renewals r JOIN subscriptions s ON s.id = r.subscription_id
		WHERE s.ledger_id = ? AND NOT r.skipped AND r.date BETWEEN ? AND ?
		GROUP BY 1`, ledgerID, first.Format(dateLayout), last.AddDate(0, 1, -1).Format(dateLayout))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	got := map[string]MonthTotal{}
	for rows.Next() {
		var m MonthTotal
		var cents int64
		if err := rows.Scan(&m.Month, &cents, &m.Count); err != nil {
			return nil, err
		}
		m.Total = fromCents(cents)
		got[m.Month] = m
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]MonthTotal, 0, n)
	for m := first; !m.After(last); m = m.AddDate(0, 1, 0) {
		key := m.Format(monthLayout)
		mt, ok := got[key]
		if !ok {
			mt = MonthTotal{Month: key}
		}
		out = append(out, mt)
	}
	return out, nil
}
