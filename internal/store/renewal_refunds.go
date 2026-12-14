package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"time"
)

// A renewal paid from a balance has no entry in the ledger to refund, so
// it's refunded by itself, as one with an entry is through it: part of it
// back comes off it; all of it back removes it (kept, to be brought back),
// and, when it was its subscription's latest, cancels the subscription.

// ErrRefundEntry is returned for a renewal with an entry: refunded through it.
var ErrRefundEntry = errors.New("this renewal added an entry: refund that entry")

// RenewalRefund is what came of refunding a renewal: Reduced, part of it
// back, as it now is; or Removed, all of it, as it was, and Cancelled, the
// subscription that ended with it.
type RenewalRefund struct {
	Reduced   *LedgerRenewal `json:"reduced,omitempty"`
	Removed   *Renewal       `json:"removed,omitempty"`
	Cancelled *Subscription  `json:"cancelled,omitempty"`
}

// RefundRenewal refunds a renewal paid from a balance: back is what came
// back, in the renewal's currency (what it was paid in when another than
// the ledger's); nil, or all of it, refunds it in full. cancel says whether
// its subscription ends with it, as RefundInput.Cancel does.
func (s *Store) RefundRenewal(ctx context.Context, ledgerID, subscriptionID, id int64, back *float64, cancel *bool, today time.Time) (*RenewalRefund, error) {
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
	if was.EntryID != nil {
		return nil, ErrRefundEntry
	}
	had, _ := toCents(*was.Amount)
	// What it came to in its own currency, and what came back in it.
	total := had
	if was.OrigAmount != nil {
		total, _ = toCents(*was.OrigAmount)
	}
	off := total
	if back != nil {
		if off, err = toCents(math.Abs(*back)); err != nil {
			return nil, err
		}
		if off == 0 {
			return nil, errors.New("say what came back: more than zero")
		}
		if off > total {
			return nil, errors.New("the refund is more than the renewal came to")
		}
	}
	if off < total {
		// Part of it: in the ledger's currency at the rate it was paid at.
		offLedger := off
		var orig sql.NullInt64
		if was.OrigAmount != nil && total > 0 {
			offLedger = int64(math.Round(float64(had) * float64(off) / float64(total)))
			orig = sql.NullInt64{Int64: total - off, Valid: true}
		}
		if err := takeOffRenewal(ctx, tx, &was.Renewal, had-offLedger, was.Date, orig, was.OrigCurrency, offLedger); err != nil {
			return nil, err
		}
		out, err := s.getLedgerRenewal(ctx, tx, ledgerID, subscriptionID, id)
		if err != nil {
			return nil, err
		}
		// Its subscription ended with it, when asked.
		ended := ""
		if was.ExtraOf == nil && endsWith(cancel, false) {
			if ended, err = s.endByRefund(ctx, tx, ledgerID, subscriptionID, today); err != nil {
				return nil, err
			}
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		res := &RenewalRefund{Reduced: out}
		if ended != "" {
			if res.Cancelled, err = s.GetSubscription(ctx, ledgerID, subscriptionID, today); err != nil {
				return nil, err
			}
		}
		return res, nil
	}

	// All of it: gone, kept to come back; and its subscription ended with it, when it was the latest.
	var latest int64
	if err := tx.QueryRowContext(ctx, `SELECT MAX(id) FROM subscription_renewals WHERE subscription_id = ? AND extra_of IS NULL`, subscriptionID).Scan(&latest); err != nil {
		return nil, err
	}
	r := deletedRenewal{ID: was.ID, SubscriptionID: was.SubscriptionID, Note: was.Note, ExtraOf: was.ExtraOf, CreatedAt: was.CreatedAt}
	var amount, orig sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT due_date, date, amount, orig_amount, orig_currency, prev_amount, prev_anchor, refunded FROM subscription_renewals WHERE id = ?`, id).
		Scan(&r.DueDate, &r.Date, &amount, &orig, &r.OrigCurrency, &r.PrevAmount, &r.PrevAnchor, &r.Refunded); err != nil {
		return nil, err
	}
	if amount.Valid {
		r.Amount = &amount.Int64
	}
	if orig.Valid {
		r.OrigAmount = &orig.Int64
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM subscription_renewals WHERE id = ?`, id); err != nil {
		return nil, err
	}
	c := change{}
	c.add("due_date", nil, was.DueDate)
	renewalChange(c, &was.Renewal)
	if err := logSubscription(ctx, tx, subscriptionID, SubscriptionRefunded, c); err != nil {
		return nil, err
	}
	res := &RenewalRefund{Removed: &was.Renewal}
	if was.ExtraOf == nil && endsWith(cancel, latest == id) {
		if r.Ended, err = s.endByRefund(ctx, tx, ledgerID, subscriptionID, today); err != nil {
			return nil, err
		}
	}
	b, _ := json.Marshal(r)
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO deleted_renewals (id, ledger_id, subscription_id, renewal, deleted_at) VALUES (?, ?, ?, ?, ?)`,
		id, ledgerID, subscriptionID, string(b), now()); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if r.Ended != "" {
		if res.Cancelled, err = s.GetSubscription(ctx, ledgerID, subscriptionID, today); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// RestoreRenewal takes back a renewal's refund in full: the renewal back as
// it was, and its subscription resumed if that refund cancelled it (and
// it's still as that left it).
func (s *Store) RestoreRenewal(ctx context.Context, ledgerID, subscriptionID, id int64, today time.Time) (*LedgerRenewal, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var kept string
	err = tx.QueryRowContext(ctx, `SELECT renewal FROM deleted_renewals WHERE ledger_id = ? AND subscription_id = ? AND id = ?`, ledgerID, subscriptionID, id).Scan(&kept)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var r deletedRenewal
	if err := json.Unmarshal([]byte(kept), &r); err != nil {
		return nil, err
	}
	res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO subscription_renewals (id, subscription_id, due_date, date, amount, orig_amount, orig_currency, entry_id, skipped, prev_amount, prev_anchor, note, refunded, extra_of, created_at)
		SELECT ?, sb.id, ?, ?, ?, ?, ?, NULL, 0, ?, ?, ?, ?, ?, ? FROM subscriptions sb WHERE sb.id = ? AND sb.ledger_id = ?`,
		r.ID, r.DueDate, r.Date, r.Amount, r.OrigAmount, r.OrigCurrency, r.PrevAmount, r.PrevAnchor, r.Note, r.Refunded, r.ExtraOf, r.CreatedAt, subscriptionID, ledgerID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, errors.New("this renewal can't be brought back: its place has been taken")
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM deleted_renewals WHERE ledger_id = ? AND id = ?`, ledgerID, id); err != nil {
		return nil, err
	}
	out, err := s.getLedgerRenewal(ctx, tx, ledgerID, subscriptionID, id)
	if err != nil {
		return nil, err
	}
	c := change{}
	c.add("due_date", nil, r.DueDate)
	renewalChange(c, &out.Renewal)
	if err := logSubscription(ctx, tx, subscriptionID, SubscriptionRestored, c); err != nil {
		return nil, err
	}
	if r.Ended != "" {
		res, err := tx.ExecContext(ctx, `UPDATE subscriptions SET ended_on = '', updated_at = ? WHERE id = ? AND ledger_id = ? AND ended_on = ?`, now(), subscriptionID, ledgerID, r.Ended)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			c := change{}
			c.add("ended_on", r.Ended, "")
			if err := logSubscription(ctx, tx, subscriptionID, SubscriptionResumed, c); err != nil {
				return nil, err
			}
		}
	}
	return out, tx.Commit()
}
