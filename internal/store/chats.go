package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

// Agent chats are the conversations on the agent page. The messages are kept
// as the agent package writes them (JSON), so a conversation can be shown
// again and continued.

const maxChats = 200 // per user; the oldest go first

type ChatSummary struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
	// Shared with the members of a ledger, to read: the link's id, and the ledger.
	ShareID     string `json:"share_id,omitempty"`
	ShareLedger int64  `json:"share_ledger,omitempty"`
	// Model is the saved model it was last continued with (only from
	// GetChat).
	Model string `json:"model,omitempty"`
}

type Chat struct {
	ChatSummary
	Messages json.RawMessage `json:"messages"`
}

func chatTitle(title string) string {
	title = strings.Join(strings.Fields(title), " ")
	if utf8.RuneCountInString(title) > 80 {
		title = string([]rune(title)[:79]) + "…"
	}
	if title == "" {
		title = "New chat"
	}
	return title
}

// chatShareCols are a conversation's share, '' and 0 when it isn't shared
// (its ledger deleted, it isn't).
const chatShareCols = `CASE WHEN share_ledger IS NULL THEN '' ELSE share_id END, COALESCE(share_ledger, 0)`

// NewChatID returns a random id for a new conversation.
func NewChatID() string { return randomHex(8) }

func (s *Store) ListChats(ctx context.Context, userID int64) ([]ChatSummary, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, title, created_at, updated_at, `+chatShareCols+` FROM agent_chats
		WHERE user_id = ? ORDER BY updated_at DESC, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChatSummary{}
	for rows.Next() {
		var c ChatSummary
		if err := rows.Scan(&c.ID, &c.Title, &c.CreatedAt, &c.UpdatedAt, &c.ShareID, &c.ShareLedger); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) GetChat(ctx context.Context, userID int64, id string) (*Chat, error) {
	var c Chat
	var msgs string
	err := s.db.QueryRowContext(ctx, `SELECT id, title, messages, created_at, updated_at, model, `+chatShareCols+` FROM agent_chats WHERE user_id = ? AND id = ?`,
		userID, id).Scan(&c.ID, &c.Title, &msgs, &c.CreatedAt, &c.UpdatedAt, &c.Model, &c.ShareID, &c.ShareLedger)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	c.Messages = json.RawMessage(msgs)
	return &c, nil
}

// SaveChat creates or replaces a conversation, continued with the saved
// model given. The title is kept from the first save.
func (s *Store) SaveChat(ctx context.Context, userID int64, id, title, model string, messages json.RawMessage) error {
	ts := now()
	_, err := s.db.ExecContext(ctx, `INSERT INTO agent_chats (id, user_id, title, model, messages, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (user_id, id) DO UPDATE SET messages = excluded.messages, model = excluded.model, updated_at = excluded.updated_at`,
		id, userID, chatTitle(title), model, string(messages), ts, ts)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM agent_chats WHERE user_id = ? AND id NOT IN
		(SELECT id FROM agent_chats WHERE user_id = ? ORDER BY updated_at DESC LIMIT ?)`, userID, userID, maxChats)
	return err
}

func (s *Store) DeleteChat(ctx context.Context, userID int64, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM agent_chats WHERE user_id = ? AND id = ?`, userID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ShareChat shares a conversation of userID's with the members of a ledger,
// to read, and returns the link's id: the one it has if it's shared already
// (with this ledger or another), else a new one.
func (s *Store) ShareChat(ctx context.Context, userID int64, id string, ledgerID int64) (string, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE agent_chats SET
		share_id = CASE WHEN share_id IS NULL OR share_ledger IS NULL THEN ? ELSE share_id END, share_ledger = ?
		WHERE user_id = ? AND id = ?`, randomHex(12), ledgerID, userID, id)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	var share string
	err = s.db.QueryRowContext(ctx, `SELECT share_id FROM agent_chats WHERE user_id = ? AND id = ?`, userID, id).Scan(&share)
	return share, err
}

// UnshareChat stops sharing a conversation: its link no longer opens it.
func (s *Store) UnshareChat(ctx context.Context, userID int64, id string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE agent_chats SET share_id = NULL, share_ledger = NULL WHERE user_id = ? AND id = ?`, userID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SharedChat is a shared conversation, by its link's id, with whose it is
// (their name, or email); ErrNotFound if no conversation is shared so. Who
// may read it (the ledger's members) is the caller's to check.
func (s *Store) SharedChat(ctx context.Context, shareID string) (*Chat, int64, string, error) {
	var c Chat
	var msgs, owner string
	var ownerID int64
	err := s.db.QueryRowContext(ctx, `SELECT c.id, c.title, c.messages, c.created_at, c.updated_at, c.share_id, c.share_ledger,
		u.id, COALESCE(NULLIF(u.name, ''), u.email)
		FROM agent_chats c JOIN users u ON u.id = c.user_id WHERE c.share_id = ? AND c.share_ledger IS NOT NULL`, shareID).
		Scan(&c.ID, &c.Title, &msgs, &c.CreatedAt, &c.UpdatedAt, &c.ShareID, &c.ShareLedger, &ownerID, &owner)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, "", ErrNotFound
	}
	if err != nil {
		return nil, 0, "", err
	}
	c.Messages = json.RawMessage(msgs)
	return &c, ownerID, owner, nil
}
