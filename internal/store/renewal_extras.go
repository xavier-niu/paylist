package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// An extra cost is what a subscription came to beyond its renewal, in the
// cycle that renewal paid for: a phone plan's calls past its allowance, say.
// Paid the same way as the renewal, and in its currency, it's added onto it:
// its amount, and its entry's, grow by it. Paid another way, or in another
// currency, or on a card in another month than the renewal (its entry stays
// in the month it was paid in), it's an entry of its own, kept
// beside the renewal as an extra of it (extra_of): listed with the renewals
// and counted in what the subscription came to, but no renewal itself, so it
// moves nothing along, and the subscription's amount stays as it is.

// ExtraInput is an extra cost of a renewal.
type ExtraInput struct {
	// Amount is what it came to, in the ledger's currency: more than zero.
	Amount float64 `json:"amount"`
	// OrigAmount and OrigCurrency are what it was in another currency than
	// the ledger's. Left out, it was paid in the ledger's.
	OrigAmount   *float64 `json:"orig_amount"`
	OrigCurrency *string  `json:"orig_currency"`
	// InLedger and Card are how it was paid: as its renewal when nil.
	InLedger *bool   `json:"in_ledger"`
	Card     *string `json:"card"`
	// Date is when it was paid, for an entry of its own: today when nil.
	Date *string `json:"date"`
	// Note says what it was for.
	Note *string `json:"note"`
}

// ErrNoCycle is returned for an extra cost dated before anything of its
// subscription was paid: there's no cycle it belongs to.
var ErrNoCycle = errors.New("nothing of it was paid by then: an extra cost belongs to the cycle of a renewal paid on or before its day")

// RenewalOn is the renewal whose cycle date (YYYY-MM-DD) falls in: the one
// paid latest on or before it, skipped ones and extra costs aside. A cost
// from the day before a renewal belongs to the cycle before it; from its
// day on, to its own.
func (s *Store) RenewalOn(ctx context.Context, ledgerID, subscriptionID int64, date string) (*Renewal, error) {
	d, err := ParseDate(date)
	if err != nil {
		return nil, err
	}
	on := d.Format(dateLayout)
	rs, err := s.Renewals(ctx, ledgerID, subscriptionID)
	if err != nil {
		return nil, err
	}
	var best *Renewal
	for i := range rs {
		r := &rs[i]
		if r.Skipped || r.ExtraOf != nil || r.Date == "" || r.Date > on {
			continue
		}
		if best == nil || r.Date > best.Date || (r.Date == best.Date && r.ID > best.ID) {
			best = r
		}
	}
	if best == nil {
		return nil, ErrNoCycle
	}
	return best, nil
}

// ErrNoLastCycle is returned for an extra cost of the cycle before a renewal
// being confirmed when nothing was paid before it.
var ErrNoLastCycle = errors.New("nothing was paid before this renewal: there's no last cycle for an extra cost")

// RenewWithExtra confirms a subscription's next renewal, as Renew, and with
// extra an extra cost of the cycle before it, billed with it (a phone plan's
// calls past last cycle's allowance): of the renewal paid latest before this
// one, paid on this one's day. That goes onto it as AddRenewalExtra decides:
// on a card, onto its entry only in the month it was paid, else an entry of
// its own. Both are recorded, or neither; the extra is returned too.
func (s *Store) RenewWithExtra(ctx context.Context, ledgerID, id int64, in RenewInput, extra *ExtraInput, today time.Time) (*Renewal, *Subscription, *LedgerRenewal, error) {
	if extra == nil {
		rn, sb, err := s.Renew(ctx, ledgerID, id, in, today)
		return rn, sb, nil, err
	}
	if in.Skip {
		return nil, nil, nil, errors.New("an extra cost of the last cycle comes with a renewal paid, not one skipped")
	}
	if extra.Amount <= 0 {
		return nil, nil, nil, errors.New("an extra cost is more than zero")
	}
	rs, err := s.Renewals(ctx, ledgerID, id)
	if err != nil {
		return nil, nil, nil, err
	}
	var last *Renewal
	for i := range rs {
		r := &rs[i]
		if r.Skipped || r.ExtraOf != nil || r.Date == "" {
			continue
		}
		if last == nil || r.Date > last.Date || (r.Date == last.Date && r.ID > last.ID) {
			last = r
		}
	}
	if last == nil {
		return nil, nil, nil, ErrNoLastCycle
	}
	rn, _, err := s.Renew(ctx, ledgerID, id, in, today)
	if err != nil {
		return nil, nil, nil, err
	}
	x := *extra
	x.Date = &rn.Date
	added, err := s.AddRenewalExtra(ctx, ledgerID, id, last.ID, x, today)
	if err != nil {
		// Neither, then: the renewal taken back.
		if _, _, uerr := s.UndoRenewal(ctx, ledgerID, id, rn.ID, today); uerr != nil {
			return nil, nil, nil, errors.Join(err, uerr)
		}
		return nil, nil, nil, err
	}
	sb, err := s.GetSubscription(ctx, ledgerID, id, today)
	return rn, sb, added, err
}

// ErrExtraOfExtra is returned for an extra cost of an extra cost.
var ErrExtraOfExtra = errors.New("an extra cost is added to a renewal, not to another extra cost")

// AddRenewalExtra adds an extra cost to a confirmed renewal. Paid as the
// renewal was (the same card, in the month it was paid, or a balance as it
// was), it's added onto the renewal, which is returned as it now is; paid
// another way, it's an extra of its own, with its entry, and that is returned.
func (s *Store) AddRenewalExtra(ctx context.Context, ledgerID, subscriptionID, id int64, in ExtraInput, today time.Time) (*LedgerRenewal, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	was, err := s.getLedgerRenewal(ctx, tx, ledgerID, subscriptionID, id)
	if err != nil {
		return nil, err
	}
	if was.Skipped || was.Amount == nil {
		return nil, ErrRenewalSkipped
	}
	if was.ExtraOf != nil {
		return nil, ErrExtraOfExtra
	}
	cents, err := toCents(in.Amount)
	if err != nil {
		return nil, err
	}
	if cents <= 0 {
		return nil, errors.New("an extra cost is more than zero")
	}
	note := ""
	if in.Note != nil {
		if note = strings.TrimSpace(*in.Note); len([]rune(note)) > 500 {
			return nil, errors.New("a note can be at most 500 characters")
		}
	}
	inLedger := was.EntryID != nil
	if in.InLedger != nil {
		inLedger = *in.InLedger
	}
	card := was.Card
	if in.Card != nil {
		card = strings.TrimSpace(*in.Card)
	}
	extraOrig, extraCur, err := origFields(in.OrigAmount, in.OrigCurrency)
	if err != nil {
		return nil, err
	}
	// The same way: the same card (or a balance, as it was), in the same currency.
	same := inLedger == (was.EntryID != nil) && (!inLedger || strings.EqualFold(card, was.Card)) && extraCur == was.OrigCurrency
	// On a card, in the renewal's month too: one paid last month keeps its entry there, the extra one of its own now.
	if same && inLedger {
		on := today.Format(dateLayout)
		if in.Date != nil && strings.TrimSpace(*in.Date) != "" {
			d, err := ParseDate(*in.Date)
			if err != nil {
				return nil, err
			}
			on = d.Format(dateLayout)
		}
		same = on[:7] == was.Date[:7]
	}
	if !same {
		return s.addExtraOfItsOwn(ctx, tx, ledgerID, was, cents, inLedger, card, note, in, today)
	}

	// Onto the renewal: it comes to that much more, and in its own currency too.
	had, _ := toCents(*was.Amount)
	total := had + cents
	var orig sql.NullInt64
	origCur := ""
	if was.OrigAmount != nil && extraCur != "" {
		o, _ := toCents(*was.OrigAmount)
		orig, origCur = sql.NullInt64{Int64: o + extraOrig.Int64, Valid: true}, was.OrigCurrency
	}
	x := &renewalExtra{id: id, c: change{}}
	x.c.add("extra", nil, roundCents(fromCents(cents)))
	if note != "" {
		joined := note
		if was.Note != "" {
			joined = was.Note + " · " + note
		}
		if len([]rune(joined)) > 500 {
			return nil, errors.New("a note can be at most 500 characters")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE subscription_renewals SET note = ? WHERE id = ?`, joined, id); err != nil {
			return nil, err
		}
		x.c.add("note", was.Note, joined)
	}
	ctx = context.WithValue(ctx, renewalExtraKey{}, x)
	done := false
	if was.EntryID != nil {
		// Through its entry, which brings the renewal along (syncRenewal).
		amount := fromCents(total)
		ein := EntryInput{Amount: &amount}
		if orig.Valid {
			o := fromCents(orig.Int64)
			ein.OrigAmount, ein.OrigCurrency = &o, &origCur
		}
		switch err := s.updateEntry(ctx, tx, ledgerID, *was.EntryID, ein); {
		case errors.Is(err, ErrNotFound):
			// Its entry is gone: the renewal by itself.
		case err != nil:
			return nil, err
		default:
			done = true
		}
	}
	if !done {
		if err := setRenewal(ctx, tx, &was.Renewal, total, was.Date, orig, origCur); err != nil {
			return nil, err
		}
	}
	out, err := s.getLedgerRenewal(ctx, tx, ledgerID, subscriptionID, id)
	if err != nil {
		return nil, err
	}
	return out, tx.Commit()
}

// addExtraOfItsOwn records an extra cost paid another way than its renewal:
// a row beside it, with its own entry unless it came from a balance.
func (s *Store) addExtraOfItsOwn(ctx context.Context, tx *sql.Tx, ledgerID int64, was *LedgerRenewal, cents int64, inLedger bool, card, note string, in ExtraInput, today time.Time) (*LedgerRenewal, error) {
	sb, err := s.getSubscription(ctx, tx, ledgerID, was.SubscriptionID)
	if err != nil {
		return nil, err
	}
	date := today.Format(dateLayout)
	if in.Date != nil && strings.TrimSpace(*in.Date) != "" {
		d, err := ParseDate(*in.Date)
		if err != nil {
			return nil, err
		}
		date = d.Format(dateLayout)
	}
	orig, origCur, err := origFields(in.OrigAmount, in.OrigCurrency)
	if err != nil {
		return nil, err
	}
	var entry sql.NullInt64
	if inLedger {
		amount := fromCents(cents)
		ein := EntryInput{Name: &sb.Name, Amount: &amount, Date: &date, Type: &was.Type, Card: &card}
		if origCur != "" {
			o := fromCents(orig.Int64)
			ein.OrigAmount, ein.OrigCurrency = &o, &origCur
		}
		eid, err := s.insertEntry(ctx, tx, ledgerID, ein)
		if err != nil {
			return nil, err
		}
		entry = sql.NullInt64{Int64: eid, Valid: true}
	}
	subCents, _ := toCents(sb.Amount)
	res, err := tx.ExecContext(ctx, `INSERT INTO subscription_renewals (subscription_id, due_date, date, amount, orig_amount, orig_currency, entry_id, prev_amount, prev_anchor, note, extra_of, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, sb.ID, was.DueDate, date, cents, orig, origCur, entry, subCents, sb.Anchor, note, was.ID, now())
	if err != nil {
		return nil, err
	}
	nid, _ := res.LastInsertId()
	c := change{}
	c.add("due_date", nil, was.DueDate)
	c.add("date", nil, date)
	c.add("paid", nil, roundCents(fromCents(cents)))
	if origCur != "" {
		c.add("orig", nil, origText(orig, origCur))
	}
	if inLedger {
		c.add("card", nil, card)
	} else {
		c.add("paid_with", nil, "balance")
	}
	c.add("note", "", note)
	if err := logSubscription(ctx, tx, sb.ID, SubscriptionExtraAdded, c); err != nil {
		return nil, err
	}
	out, err := s.getLedgerRenewal(ctx, tx, ledgerID, sb.ID, nid)
	if err != nil {
		return nil, err
	}
	return out, tx.Commit()
}
