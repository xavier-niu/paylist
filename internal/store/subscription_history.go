package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
)

// Each subscription keeps its history, as an entry does: who added it, who
// changed what (from what to what), each renewal confirmed, skipped or taken
// back or put right, each renewal's entry deleted, and its cancelling and resuming; with
// when, and through what: the app, the agent or MCP.

// What happened to a subscription.
const (
	SubscriptionCreated        = "created"
	SubscriptionChanged        = "changed"
	SubscriptionRenewed        = "renewed"         // a renewal confirmed as paid
	SubscriptionSkipped        = "skipped"         // a renewal not charged
	SubscriptionUndone         = "undone"          // the latest renewal taken back
	SubscriptionRenewalChanged = "renewal_changed" // a confirmed renewal put right: when it was paid, what it came to
	SubscriptionEntryDeleted   = "entry_deleted"   // a renewal's entry deleted (or refunded in full), the renewal kept
	SubscriptionEntryRestored  = "entry_restored"  // that entry brought back
	SubscriptionExtraAdded     = "extra_added"     // an extra cost of a renewal, paid another way: an entry of its own
	SubscriptionExtraRemoved   = "extra_removed"   // that extra cost removed
	SubscriptionRefunded       = "refunded"        // a renewal paid from a balance refunded in full: gone
	SubscriptionRestored       = "restored"        // that refund taken back: the renewal back
	SubscriptionCancelled      = "cancelled"
	SubscriptionResumed        = "resumed"
)

// subscriptionChanges is what changed from was to sb, field by field, as
// the API names them; amounts in the subscription's currency.
func subscriptionChanges(was, sb *Subscription) change {
	c := change{}
	c.add("name", was.Name, sb.Name)
	c.add("amount", roundCents(was.Amount), roundCents(sb.Amount))
	c.add("currency", was.Currency, sb.Currency)
	c.add("type", was.Type, sb.Type)
	c.add("card", was.Card, sb.Card)
	c.add("every", was.Every, sb.Every)
	c.add("unit", was.Unit, sb.Unit)
	c.add("next_date", was.NextDate, sb.NextDate)
	c.add("started_on", was.StartedOn, sb.StartedOn)
	c.add("in_ledger", was.InLedger, sb.InLedger)
	c.add("note", was.Note, sb.Note)
	c.add("ended_on", was.EndedOn, sb.EndedOn)
	return c
}

// logSubscription records a step in a subscription's history, by whoever ctx says.
func logSubscription(ctx context.Context, tx *sql.Tx, subscriptionID int64, action string, c change) error {
	if action == SubscriptionChanged && len(c) == 0 {
		return nil
	}
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	a := actorOf(ctx)
	var user sql.NullInt64
	if a.UserID != 0 {
		user = sql.NullInt64{Int64: a.UserID, Valid: true}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO subscription_events (subscription_id, user_id, via, action, changes, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		subscriptionID, user, a.Via, action, string(b), now())
	return err
}

// renewalChange adds a renewal as its history keeps it: when it was paid,
// what in the ledger's currency, and what in another, "12.50 USD".
func renewalChange(c change, rn *Renewal) {
	if rn.Date != "" {
		c.add("date", nil, rn.Date)
	}
	if rn.Amount != nil {
		c.add("paid", nil, roundCents(*rn.Amount))
	}
	if rn.OrigAmount != nil && rn.OrigCurrency != "" {
		c.add("orig", nil, fmt.Sprintf("%.2f %s", *rn.OrigAmount, rn.OrigCurrency))
	}
}

// SubscriptionHistory is a subscription's history, oldest first. One added
// before history was kept starts with its first step since.
func (s *Store) SubscriptionHistory(ctx context.Context, ledgerID, id int64) ([]EntryEvent, error) {
	if _, err := s.getSubscription(ctx, s.db, ledgerID, id); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT ev.id, ev.action, ev.changes, COALESCE(ev.user_id, 0),
			COALESCE(NULLIF(u.name, ''), u.email, ''), COALESCE(u.name, ''), COALESCE(u.email, ''), ev.via, ev.created_at
		FROM subscription_events ev LEFT JOIN users u ON u.id = ev.user_id
		WHERE ev.subscription_id = ? ORDER BY ev.id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []EntryEvent{}
	for rows.Next() {
		var ev EntryEvent
		var changes string
		if err := rows.Scan(&ev.ID, &ev.Action, &changes, &ev.UserID, &ev.By, &ev.ByName, &ev.ByEmail, &ev.Via, &ev.At); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(changes), &ev.Changes)
		out = append(out, ev)
	}
	return out, rows.Err()
}
