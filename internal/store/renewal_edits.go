package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// A renewal once confirmed can be put right: when it was paid and what it
// came to (in the ledger's currency, and in another). Its entry, when it
// added one, changes with it; and an entry changed in the ledger takes its
// renewal along, so the two never disagree. And a ledger's renewals, across
// its subscriptions, read as a table.

// ErrRenewalSkipped is a change asked of a renewal that was skipped: nothing was paid.
var ErrRenewalSkipped = errors.New("that renewal was skipped: nothing was paid to change")

// ErrNotInItsCurrency is a renewal asked to set its subscription's amount
// from now on, paid in neither the subscription's currency nor alongside it.
var ErrNotInItsCurrency = errors.New("that renewal wasn't paid in its subscription's currency: change the subscription's amount itself")

// RenewalInput changes a confirmed renewal (nil: unchanged). As an entry's:
// an empty OrigCurrency clears what it was in another currency, and a new
// Amount alone clears it too.
type RenewalInput struct {
	Date         *string  `json:"date"`
	Amount       *float64 `json:"amount"`
	OrigAmount   *float64 `json:"orig_amount"`
	OrigCurrency *string  `json:"orig_currency"`
	// Note is the renewal's note, such as why it was put right; "" clears it.
	Note *string `json:"note"`
	// FromNowOn makes what it came to (in its subscription's currency) its
	// subscription's amount, for the renewals after; else only it changes.
	FromNowOn bool `json:"from_now_on"`
	// InLedger is how it was paid: with a card, an entry in the ledger
	// (added when it had none); or from a balance, no entry (its entry
	// deleted, kept to be brought back). Nil: as it is.
	InLedger *bool `json:"in_ledger"`
	// Type and Card are its entry's, when it has or gets one; with none,
	// its subscription's when nil.
	Type *string `json:"type"`
	Card *string `json:"card"`
}

// LedgerRenewal is a renewal with its subscription's name, and the type
// and card it went into the ledger with (its entry's; the subscription's
// type when it added none, and no card).
type LedgerRenewal struct {
	Renewal
	Name string `json:"name"`
	Type string `json:"type"`
	Card string `json:"card"`
}

// RenewalFilter picks a ledger's renewals: from and to (YYYY-MM-DD, by when
// each was paid, or due for one skipped), and one subscription; each when set.
type RenewalFilter struct {
	From, To       string
	SubscriptionID int64
}

const renewalDay = `COALESCE(NULLIF(r.date, ''), r.due_date)`

// LedgerRenewals are a ledger's renewals, confirmed or skipped, the latest first.
func (s *Store) LedgerRenewals(ctx context.Context, ledgerID int64, f RenewalFilter) ([]LedgerRenewal, error) {
	q := `SELECT ` + renewalCols + `, sb.name, COALESCE(e.type, sb.type), COALESCE(e.card, '')
		FROM subscription_renewals r JOIN subscriptions sb ON sb.id = r.subscription_id
		LEFT JOIN entries e ON e.id = r.entry_id
		WHERE sb.ledger_id = ?`
	args := []any{ledgerID}
	if f.From != "" {
		q += ` AND ` + renewalDay + ` >= ?`
		args = append(args, f.From)
	}
	if f.To != "" {
		q += ` AND ` + renewalDay + ` <= ?`
		args = append(args, f.To)
	}
	if f.SubscriptionID != 0 {
		q += ` AND r.subscription_id = ?`
		args = append(args, f.SubscriptionID)
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY `+renewalDay+` DESC, r.id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LedgerRenewal{}
	for rows.Next() {
		var lr LedgerRenewal
		var name, typ, card string
		rn, err := scanRenewal(scanPlus{rows, []any{&name, &typ, &card}})
		if err != nil {
			return nil, err
		}
		lr.Renewal, lr.Name, lr.Type, lr.Card = *rn, name, typ, card
		out = append(out, lr)
	}
	return out, rows.Err()
}

// RenewalYears are the years a ledger has renewals in, the latest first.
func (s *Store) RenewalYears(ctx context.Context, ledgerID int64) ([]int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT CAST(substr(`+renewalDay+`, 1, 4) AS INTEGER) AS y
		FROM subscription_renewals r JOIN subscriptions sb ON sb.id = r.subscription_id
		WHERE sb.ledger_id = ? ORDER BY y DESC`, ledgerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int{}
	for rows.Next() {
		var y int
		if err := rows.Scan(&y); err != nil {
			return nil, err
		}
		out = append(out, y)
	}
	return out, rows.Err()
}

// scanPlus scans a renewal's columns and then more.
type scanPlus struct {
	row  interface{ Scan(...any) error }
	more []any
}

func (p scanPlus) Scan(dest ...any) error { return p.row.Scan(append(dest, p.more...)...) }

// getLedgerRenewal is one of a ledger's renewals, by its subscription and id.
func (s *Store) getLedgerRenewal(ctx context.Context, q querier, ledgerID, subscriptionID, id int64) (*LedgerRenewal, error) {
	var lr LedgerRenewal
	var name, typ, card string
	rn, err := scanRenewal(scanPlus{q.QueryRowContext(ctx, `SELECT `+renewalCols+`, sb.name, COALESCE(e.type, sb.type), COALESCE(e.card, '')
		FROM subscription_renewals r JOIN subscriptions sb ON sb.id = r.subscription_id
		LEFT JOIN entries e ON e.id = r.entry_id
		WHERE sb.ledger_id = ? AND r.subscription_id = ? AND r.id = ?`, ledgerID, subscriptionID, id), []any{&name, &typ, &card}})
	if err != nil {
		return nil, err
	}
	lr.Renewal, lr.Name, lr.Type, lr.Card = *rn, name, typ, card
	return &lr, nil
}

// UpdateRenewal changes a confirmed renewal: when it was paid, what it came
// to, and its note. Its entry, when it has one, changes with it (and keeps
// the change in its history). The subscription's own amount stays as it is,
// unless asked to take what the renewal came to from now on.
func (s *Store) UpdateRenewal(ctx context.Context, ledgerID, subscriptionID, id int64, in RenewalInput) (*LedgerRenewal, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	was, err := s.getLedgerRenewal(ctx, tx, ledgerID, subscriptionID, id)
	if err != nil {
		return nil, err
	}
	if was.Skipped {
		return nil, ErrRenewalSkipped
	}
	if was.ExtraOf != nil {
		// An extra cost says nothing of what the renewals after will cost.
		in.FromNowOn = false
	}
	// The note: written now, and told in the same step of the history as what else changes.
	extra := &renewalExtra{id: id, c: change{}}
	if in.Note != nil {
		note := strings.TrimSpace(*in.Note)
		if len([]rune(note)) > 500 {
			return nil, errors.New("a note can be at most 500 characters")
		}
		if note != was.Note {
			if _, err := tx.ExecContext(ctx, `UPDATE subscription_renewals SET note = ? WHERE id = ?`, note, id); err != nil {
				return nil, err
			}
			extra.c.add("note", was.Note, note)
		}
	}
	// How it was paid: told with the rest; the entry added or deleted at the end (finishRenewal).
	switch {
	case in.InLedger != nil && !*in.InLedger && was.EntryID != nil:
		extra.c.add("paid_with", "card", "balance")
		extra.toBalance = true
	case in.InLedger != nil && *in.InLedger && was.EntryID == nil:
		extra.c.add("paid_with", "balance", "card")
		extra.toCard = true
	}
	if was.EntryID != nil && !extra.toBalance {
		if in.Card != nil && strings.TrimSpace(*in.Card) != was.Card {
			extra.c.add("card", was.Card, strings.TrimSpace(*in.Card))
		}
		if in.Type != nil && strings.TrimSpace(*in.Type) != was.Type {
			extra.c.add("type", was.Type, strings.TrimSpace(*in.Type))
		}
	}
	ctx = context.WithValue(ctx, renewalExtraKey{}, extra)
	if in.Amount != nil {
		cents, err := toCents(*in.Amount)
		if err != nil {
			return nil, err
		}
		if cents < 0 {
			return nil, errors.New("a renewal's amount can't be below zero")
		}
	}
	if was.EntryID != nil {
		// Through its entry, which brings the renewal along (syncRenewal).
		ein := EntryInput{Amount: in.Amount, Date: in.Date, OrigAmount: in.OrigAmount, OrigCurrency: in.OrigCurrency}
		if !extra.toBalance {
			ein.Type, ein.Card = in.Type, in.Card
		}
		switch err := s.updateEntry(ctx, tx, ledgerID, *was.EntryID, ein); {
		case errors.Is(err, ErrNotFound):
			// Its entry is gone (deleted since): the renewal by itself.
		case err != nil:
			return nil, err
		default:
			return s.finishRenewal(ctx, tx, ledgerID, subscriptionID, id, in, extra)
		}
	}
	var cents, wasCents int64
	if was.Amount != nil {
		wasCents, _ = toCents(*was.Amount)
	}
	cents = wasCents
	if in.Amount != nil {
		cents, _ = toCents(*in.Amount)
	}
	date := was.Date
	if in.Date != nil {
		d, err := ParseDate(*in.Date)
		if err != nil {
			return nil, err
		}
		date = d.Format(dateLayout)
	}
	var orig sql.NullInt64
	origCur := was.OrigCurrency
	if was.OrigAmount != nil {
		orig.Int64, _ = toCents(*was.OrigAmount)
		orig.Valid = true
	}
	switch {
	case in.OrigCurrency != nil:
		if orig, origCur, err = origFields(in.OrigAmount, in.OrigCurrency); err != nil {
			return nil, err
		}
	case cents != wasCents:
		orig, origCur = sql.NullInt64{}, ""
	}
	if err := setRenewal(ctx, tx, &was.Renewal, cents, date, orig, origCur); err != nil {
		return nil, err
	}
	return s.finishRenewal(ctx, tx, ledgerID, subscriptionID, id, in, extra)
}

// renewalExtra is more that changed with a renewal (its note), to tell in
// the step of its history that says what it came to; told by itself if
// nothing else changed.
type renewalExtra struct {
	id   int64
	c    change
	told bool
	// How it was paid changes: its entry deleted, or one added.
	toBalance, toCard bool
}

type renewalExtraKey struct{}

// finishRenewal ends UpdateRenewal: the note told if it wasn't, the
// subscription's amount from now on when asked, and the renewal as it is now.
func (s *Store) finishRenewal(ctx context.Context, tx *sql.Tx, ledgerID, subscriptionID, id int64, in RenewalInput, extra *renewalExtra) (*LedgerRenewal, error) {
	if !extra.told && len(extra.c) > 0 {
		rn, err := scanRenewal(tx.QueryRowContext(ctx, `SELECT `+renewalCols+` FROM subscription_renewals r WHERE r.id = ?`, id))
		if err != nil {
			return nil, err
		}
		c := extra.c
		c["due_date"] = []any{nil, rn.DueDate}
		if err := logSubscription(ctx, tx, subscriptionID, SubscriptionRenewalChanged, c); err != nil {
			return nil, err
		}
	}
	if extra.toBalance || extra.toCard {
		if err := s.repayRenewal(ctx, tx, ledgerID, subscriptionID, id, in, extra.toCard); err != nil {
			return nil, err
		}
	}
	if in.FromNowOn {
		if err := s.renewFromNowOn(ctx, tx, ledgerID, subscriptionID, id); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.getLedgerRenewal(ctx, s.db, ledgerID, subscriptionID, id)
}

// repayRenewal changes how a renewal was paid: with a card, an entry for it
// as confirming adds (its subscription's name; the type and card given, else
// its subscription's); from a balance, its entry deleted, kept to be brought
// back, as one deleted in the ledger is.
func (s *Store) repayRenewal(ctx context.Context, tx *sql.Tx, ledgerID, subscriptionID, id int64, in RenewalInput, withCard bool) error {
	rn, err := scanRenewal(tx.QueryRowContext(ctx, `SELECT `+renewalCols+` FROM subscription_renewals r WHERE r.id = ?`, id))
	if err != nil {
		return err
	}
	if !withCard {
		if rn.EntryID == nil {
			return nil
		}
		_, err := s.deleteEntries(ctx, tx, ledgerID, []int64{*rn.EntryID}, EntryDeleted, false)
		return err
	}
	var name, typ, card string
	if err := tx.QueryRowContext(ctx, `SELECT name, type, card FROM subscriptions WHERE ledger_id = ? AND id = ?`, ledgerID, subscriptionID).Scan(&name, &typ, &card); err != nil {
		return err
	}
	if in.Type != nil {
		typ = *in.Type
	}
	if in.Card != nil {
		card = *in.Card
	}
	amount := 0.0
	if rn.Amount != nil {
		amount = *rn.Amount
	}
	ein := EntryInput{Name: &name, Amount: &amount, Date: &rn.Date, Type: &typ, Card: &card}
	if rn.OrigCurrency != "" && rn.OrigAmount != nil {
		ein.OrigAmount, ein.OrigCurrency = rn.OrigAmount, &rn.OrigCurrency
	}
	eid, err := s.insertEntry(ctx, tx, ledgerID, ein)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE subscription_renewals SET entry_id = ? WHERE id = ?`, eid, id)
	return err
}

// renewFromNowOn makes what a renewal came to its subscription's amount: in
// the ledger's currency, or in another it was paid in, the subscription's.
func (s *Store) renewFromNowOn(ctx context.Context, tx *sql.Tx, ledgerID, subscriptionID, id int64) error {
	rn, err := scanRenewal(tx.QueryRowContext(ctx, `SELECT `+renewalCols+` FROM subscription_renewals r WHERE r.id = ?`, id))
	if err != nil {
		return err
	}
	var subCur, ledgerCur string
	var subCents int64
	if err := tx.QueryRowContext(ctx, `SELECT sb.currency, sb.amount, l.currency FROM subscriptions sb JOIN ledgers l ON l.id = sb.ledger_id
		WHERE sb.ledger_id = ? AND sb.id = ?`, ledgerID, subscriptionID).Scan(&subCur, &subCents, &ledgerCur); err != nil {
		return err
	}
	var amount *float64
	switch {
	case rn.OrigCurrency != "" && rn.OrigCurrency == subCur:
		amount = rn.OrigAmount
	case rn.OrigCurrency == "" && subCur == ledgerCur:
		amount = rn.Amount
	}
	if amount == nil {
		return ErrNotInItsCurrency
	}
	cents, err := toCents(*amount)
	if err != nil {
		return err
	}
	if cents == subCents {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE subscriptions SET amount = ?, updated_at = ? WHERE ledger_id = ? AND id = ?`, cents, now(), ledgerID, subscriptionID); err != nil {
		return err
	}
	c := change{}
	c.add("amount", roundCents(fromCents(subCents)), roundCents(fromCents(cents)))
	return logSubscription(ctx, tx, subscriptionID, SubscriptionChanged, c)
}

// syncRenewal brings the renewal that added an entry (if one did) in line
// with what the entry now says was paid, and when.
func syncRenewal(ctx context.Context, tx *sql.Tx, entryID, cents int64, date string, orig sql.NullInt64, origCur string) error {
	rn, err := scanRenewal(tx.QueryRowContext(ctx, `SELECT `+renewalCols+` FROM subscription_renewals r WHERE r.entry_id = ? AND NOT r.skipped`, entryID))
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return setRenewal(ctx, tx, rn, cents, date, orig, origCur)
}

// refundRenewal takes a refund of part off the renewal that added an entry
// (if one did): it comes down to cents with its entry, noting what came back.
func refundRenewal(ctx context.Context, tx *sql.Tx, entryID, cents int64, date string, orig sql.NullInt64, origCur string, back int64) error {
	rn, err := scanRenewal(tx.QueryRowContext(ctx, `SELECT `+renewalCols+` FROM subscription_renewals r WHERE r.entry_id = ? AND NOT r.skipped`, entryID))
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return takeOffRenewal(ctx, tx, rn, cents, date, orig, origCur, back)
}

// takeOffRenewal brings a renewal down to cents (and orig) by what came back
// of it, back, kept with what came back before.
func takeOffRenewal(ctx context.Context, tx *sql.Tx, rn *Renewal, cents int64, date string, orig sql.NullInt64, origCur string, back int64) error {
	var had int64
	if rn.Refunded != nil {
		had, _ = toCents(*rn.Refunded)
	}
	x := &renewalExtra{id: rn.ID, c: change{}}
	x.c.add("refunded", nil, roundCents(fromCents(back)))
	if err := setRenewal(context.WithValue(ctx, renewalExtraKey{}, x), tx, rn, cents, date, orig, origCur); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE subscription_renewals SET refunded = ? WHERE id = ?`, had+back, rn.ID)
	return err
}

// setRenewal records a confirmed renewal as paid on date, cents (and orig
// in origCur), and the change in its subscription's history.
func setRenewal(ctx context.Context, tx *sql.Tx, rn *Renewal, cents int64, date string, orig sql.NullInt64, origCur string) error {
	if !orig.Valid || origCur == "" {
		orig, origCur = sql.NullInt64{}, ""
	}
	// Its amount changed (put right, or a refund taken back): what was noted
	// as paid back of it no longer holds. A refund notes its own after this.
	keep := rn.Amount != nil
	if keep {
		had, _ := toCents(*rn.Amount)
		keep = had == cents
	}
	if _, err := tx.ExecContext(ctx, `UPDATE subscription_renewals SET date = ?, amount = ?, orig_amount = ?, orig_currency = ?, refunded = CASE WHEN ? THEN refunded ELSE 0 END WHERE id = ?`,
		date, cents, orig, origCur, keep, rn.ID); err != nil {
		return err
	}
	var wasPaid any
	if rn.Amount != nil {
		wasPaid = roundCents(*rn.Amount)
	}
	var wasOrig sql.NullInt64
	if rn.OrigAmount != nil {
		wasOrig.Int64, _ = toCents(*rn.OrigAmount)
		wasOrig.Valid = true
	}
	c := change{}
	c.add("paid", wasPaid, roundCents(fromCents(cents)))
	c.add("date", rn.Date, date)
	c.add("orig", origText(wasOrig, rn.OrigCurrency), origText(orig, origCur))
	// What else changed with it (UpdateRenewal's note), told with it.
	if x, ok := ctx.Value(renewalExtraKey{}).(*renewalExtra); ok && x.id == rn.ID && len(c) > 0 {
		for k, v := range x.c {
			c[k] = v
		}
		x.told = true
	}
	if len(c) == 0 {
		return nil
	}
	// Which renewal: the one due then.
	c["due_date"] = []any{nil, rn.DueDate}
	return logSubscription(ctx, tx, rn.SubscriptionID, SubscriptionRenewalChanged, c)
}
