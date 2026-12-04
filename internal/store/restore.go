package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// A deleted entry (or one refunded in full, which deletes it) is kept a
// while, as it was: its fields, its id, its history and the renewal that
// added it, so it can be brought back the same entry, linked again, its
// history going on with who deleted it and who brought it back.

// deletedKept is how long a deleted entry can be brought back.
const deletedKept = 30 * 24 * time.Hour

type deletedRow struct {
	Name         string `json:"name"`
	Type         string `json:"type"`
	Amount       int64  `json:"amount"`
	Date         string `json:"date"`
	Card         string `json:"card"`
	OrigAmount   *int64 `json:"orig_amount,omitempty"`
	OrigCurrency string `json:"orig_currency,omitempty"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

type deletedEvent struct {
	UserID    *int64 `json:"user_id,omitempty"`
	Via       string `json:"via"`
	Action    string `json:"action"`
	Changes   string `json:"changes"`
	CreatedAt string `json:"created_at"`
}

// deleteEntries deletes a ledger's entries by id, why (EntryDeleted or
// EntryRefundedFully), keeping each to be brought back; a renewal's entry
// gone is noted in its subscription's history (the renewal stays, paid).
func (s *Store) deleteEntries(ctx context.Context, tx *sql.Tx, ledgerID int64, ids []int64, reason string) (int64, error) {
	ph := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := []any{ledgerID}
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := tx.QueryContext(ctx, `SELECT e.id, e.name, e.type, e.amount, e.date, e.card, e.orig_amount, e.orig_currency, e.created_at, e.updated_at,
			r.id, r.subscription_id, r.due_date
		FROM entries e LEFT JOIN subscription_renewals r ON r.entry_id = e.id
		WHERE e.ledger_id = ? AND e.id IN (`+ph+`)`, args...)
	if err != nil {
		return 0, err
	}
	type gone struct {
		id      int64
		row     deletedRow
		renewal sql.NullInt64
		sub     sql.NullInt64
		due     sql.NullString
	}
	var list []gone
	for rows.Next() {
		var g gone
		var orig sql.NullInt64
		if err := rows.Scan(&g.id, &g.row.Name, &g.row.Type, &g.row.Amount, &g.row.Date, &g.row.Card, &orig, &g.row.OrigCurrency, &g.row.CreatedAt, &g.row.UpdatedAt,
			&g.renewal, &g.sub, &g.due); err != nil {
			rows.Close()
			return 0, err
		}
		if orig.Valid {
			g.row.OrigAmount = &orig.Int64
		}
		list = append(list, g)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	a := actorOf(ctx)
	var user sql.NullInt64
	if a.UserID != 0 {
		user = sql.NullInt64{Int64: a.UserID, Valid: true}
	}
	ts := now()
	for _, g := range list {
		evs := []deletedEvent{}
		er, err := tx.QueryContext(ctx, `SELECT user_id, via, action, changes, created_at FROM entry_events WHERE entry_id = ? ORDER BY id`, g.id)
		if err != nil {
			return 0, err
		}
		for er.Next() {
			var ev deletedEvent
			var u sql.NullInt64
			if err := er.Scan(&u, &ev.Via, &ev.Action, &ev.Changes, &ev.CreatedAt); err != nil {
				er.Close()
				return 0, err
			}
			if u.Valid {
				ev.UserID = &u.Int64
			}
			evs = append(evs, ev)
		}
		er.Close()
		row, _ := json.Marshal(g.row)
		hist, _ := json.Marshal(evs)
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO deleted_entries (id, ledger_id, entry, events, renewal_id, reason, user_id, via, deleted_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			g.id, ledgerID, string(row), string(hist), g.renewal, reason, user, a.Via, ts); err != nil {
			return 0, err
		}
		if g.sub.Valid {
			c := change{}
			c.add("due_date", nil, g.due.String)
			c.add("date", g.row.Date, nil)
			c.add("paid", roundCents(fromCents(g.row.Amount)), nil)
			if reason == EntryRefundedFully {
				c["refunded"] = []any{nil, true}
			}
			if err := logSubscription(ctx, tx, g.sub.Int64, SubscriptionEntryDeleted, c); err != nil {
				return 0, err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM deleted_entries WHERE deleted_at < ?`, time.Now().Add(-deletedKept).UTC().Format(time.RFC3339)); err != nil {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM entries WHERE ledger_id = ? AND id IN (`+ph+`)`, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// RestoreEntries brings back entries deleted (or refunded in full) in the
// last 30 days, as they were: the same id (unless another entry has taken
// it since), their history, with who deleted them and who brought them
// back, and the renewal that added one, if it's still there.
func (s *Store) RestoreEntries(ctx context.Context, ledgerID int64, ids []int64) ([]Entry, error) {
	if len(ids) == 0 {
		return []Entry{}, nil
	}
	if len(ids) > 1000 {
		return nil, fmt.Errorf("bring back at most 1000 entries at a time")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	back := []int64{}
	for _, id := range ids {
		var rowJSON, evJSON, reason, via, at string
		var renewal, user sql.NullInt64
		err := tx.QueryRowContext(ctx, `SELECT entry, events, renewal_id, reason, user_id, via, deleted_at FROM deleted_entries WHERE ledger_id = ? AND id = ?`, ledgerID, id).
			Scan(&rowJSON, &evJSON, &renewal, &reason, &user, &via, &at)
		if err == sql.ErrNoRows {
			return nil, fmt.Errorf("entry %d can't be brought back: it wasn't deleted in the last 30 days", id)
		}
		if err != nil {
			return nil, err
		}
		var row deletedRow
		var evs []deletedEvent
		if err := json.Unmarshal([]byte(rowJSON), &row); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(evJSON), &evs)
		// Its type and card back in the lists, should they have gone since.
		if row.Type != "" {
			if row.Type, err = s.ensureOption(ctx, tx, ledgerID, KindType, row.Type, ""); err != nil {
				return nil, err
			}
		}
		if row.Card != "" {
			if row.Card, err = s.ensureOption(ctx, tx, ledgerID, KindCard, row.Card, ""); err != nil {
				return nil, err
			}
		}
		var orig sql.NullInt64
		if row.OrigAmount != nil {
			orig = sql.NullInt64{Int64: *row.OrigAmount, Valid: true}
		}
		// Its own id, unless another entry has it now.
		var taken int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM entries WHERE id = ?`, id).Scan(&taken); err != nil {
			return nil, err
		}
		newID := sql.NullInt64{Int64: id, Valid: taken == 0}
		res, err := tx.ExecContext(ctx, `INSERT INTO entries (id, ledger_id, name, type, amount, date, card, orig_amount, orig_currency, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			newID, ledgerID, row.Name, row.Type, row.Amount, row.Date, row.Card, orig, row.OrigCurrency, row.CreatedAt, row.UpdatedAt)
		if err != nil {
			return nil, err
		}
		eid, _ := res.LastInsertId()
		for _, ev := range evs {
			if _, err := tx.ExecContext(ctx, `INSERT INTO entry_events (entry_id, user_id, via, action, changes, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
				eid, ev.UserID, ev.Via, ev.Action, ev.Changes, ev.CreatedAt); err != nil {
				return nil, err
			}
		}
		// Who deleted it (or refunded it), and when; then who brought it back.
		if _, err := tx.ExecContext(ctx, `INSERT INTO entry_events (entry_id, user_id, via, action, changes, created_at) VALUES (?, ?, ?, ?, '{}', ?)`,
			eid, user, via, reason, at); err != nil {
			return nil, err
		}
		if err := logEntry(ctx, tx, eid, EntryRestored, change{}); err != nil {
			return nil, err
		}
		// Linked again to the renewal that added it, if that's still there without an entry.
		if renewal.Valid {
			var sub int64
			var due string
			err := tx.QueryRowContext(ctx, `SELECT r.subscription_id, r.due_date FROM subscription_renewals r JOIN subscriptions sb ON sb.id = r.subscription_id
				WHERE r.id = ? AND r.entry_id IS NULL AND sb.ledger_id = ?`, renewal.Int64, ledgerID).Scan(&sub, &due)
			switch {
			case err == nil:
				if _, err := tx.ExecContext(ctx, `UPDATE subscription_renewals SET entry_id = ? WHERE id = ?`, eid, renewal.Int64); err != nil {
					return nil, err
				}
				c := change{}
				c.add("due_date", nil, due)
				c.add("date", nil, row.Date)
				c.add("paid", nil, roundCents(fromCents(row.Amount)))
				if err := logSubscription(ctx, tx, sub, SubscriptionEntryRestored, c); err != nil {
					return nil, err
				}
			case err != sql.ErrNoRows:
				return nil, err
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM deleted_entries WHERE id = ?`, id); err != nil {
			return nil, err
		}
		back = append(back, eid)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	out := make([]Entry, 0, len(back))
	for _, id := range back {
		e, err := s.GetEntry(ctx, ledgerID, id)
		if err != nil {
			return nil, err
		}
		out = append(out, *e)
	}
	return out, nil
}
