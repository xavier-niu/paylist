// Package store persists users, sessions and each user's spending table in SQLite.
//
// Every query that touches user data is scoped by user_id; nothing here returns
// another user's rows. API keys are sealed with AES-256-GCM (see crypto.go).
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" // pure-Go driver: keeps the binary CGO-free
)

var (
	ErrNotFound           = errors.New("not found")
	ErrEmailTaken         = errors.New("an account with this email already exists")
	ErrNameTaken          = errors.New("an account with this name already exists")
	ErrInvalidCredentials = errors.New("email or password is incorrect")
	ErrSetupDone          = errors.New("this server already has accounts")
)

type Store struct {
	db     *sql.DB
	sealer *sealer
}

// Open opens (creating if needed) the database at path and applies migrations.
// secret is the 32-byte key used to encrypt stored API keys.
func Open(path string, secret []byte) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	sl, err := newSealer(secret)
	if err != nil {
		return nil, err
	}
	// Transactions take the write lock as they begin (_txlock=immediate), so
	// writes at once (the agent in the background, the page) wait their turn
	// rather than failing with "database is locked".
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	s := &Store{db: db, sealer: sl}
	if err := s.migrate(context.Background()); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Migrations run in order; PRAGMA user_version records how many have been applied.
var migrations = []string{
	`CREATE TABLE users (
		id            INTEGER PRIMARY KEY,
		email         TEXT NOT NULL UNIQUE COLLATE NOCASE,
		name          TEXT NOT NULL DEFAULT '',
		password_hash TEXT NOT NULL,
		is_admin      INTEGER NOT NULL DEFAULT 0,
		prefs         TEXT NOT NULL DEFAULT '{}',
		created_at    TEXT NOT NULL,
		updated_at    TEXT NOT NULL
	);
	CREATE TABLE sessions (
		token_hash TEXT PRIMARY KEY,
		user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		created_at TEXT NOT NULL,
		expires_at TEXT NOT NULL
	);
	CREATE INDEX sessions_user ON sessions(user_id);
	CREATE TABLE model_settings (
		user_id     INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
		active      TEXT NOT NULL DEFAULT '',
		providers   TEXT NOT NULL DEFAULT '{}',
		sealed_keys BLOB
	);
	CREATE TABLE agent_tokens (
		id           INTEGER PRIMARY KEY,
		user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		name         TEXT NOT NULL,
		token_hash   TEXT NOT NULL UNIQUE,
		hint         TEXT NOT NULL,
		created_at   TEXT NOT NULL,
		last_used_at TEXT
	);
	CREATE INDEX agent_tokens_user ON agent_tokens(user_id);
	-- The choices for an entry's type and card, like a spreadsheet's dropdowns.
	CREATE TABLE options (
		id       INTEGER PRIMARY KEY,
		user_id  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		kind     TEXT NOT NULL CHECK (kind IN ('type', 'card')),
		name     TEXT NOT NULL COLLATE NOCASE,
		color    TEXT NOT NULL DEFAULT 'gray',
		position INTEGER NOT NULL DEFAULT 0,
		UNIQUE (user_id, kind, name)
	);
	-- One row of the table. Amounts are kept in cents; type and card hold an
	-- option's name ('' for none).
	CREATE TABLE entries (
		id         INTEGER PRIMARY KEY,
		user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		name       TEXT NOT NULL,
		type       TEXT NOT NULL DEFAULT '' COLLATE NOCASE,
		amount     INTEGER NOT NULL,
		date       TEXT NOT NULL,
		card       TEXT NOT NULL DEFAULT '' COLLATE NOCASE,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	);
	CREATE INDEX entries_user_date ON entries(user_id, date);
	-- Conversations with the agent page's assistant.
	CREATE TABLE agent_chats (
		id         TEXT NOT NULL,
		user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		title      TEXT NOT NULL,
		messages   TEXT NOT NULL,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL,
		PRIMARY KEY (user_id, id)
	);
	CREATE INDEX agent_chats_recent ON agent_chats(user_id, updated_at);`,

	// Ledgers: entries and their types and cards belong to a ledger, which
	// its owner can share with editors and viewers. Each user's existing
	// entries become their personal ledger, with the user's id and currency.
	`CREATE TABLE ledgers (
		id         INTEGER PRIMARY KEY,
		owner_id   INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		name       TEXT NOT NULL,
		currency   TEXT NOT NULL DEFAULT 'CNY',
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	);
	CREATE TABLE ledger_members (
		ledger_id  INTEGER NOT NULL REFERENCES ledgers(id) ON DELETE CASCADE,
		user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		role       TEXT NOT NULL CHECK (role IN ('owner', 'editor', 'viewer')),
		created_at TEXT NOT NULL,
		PRIMARY KEY (ledger_id, user_id)
	);
	CREATE INDEX ledger_members_user ON ledger_members(user_id);
	INSERT INTO ledgers (id, owner_id, name, currency, created_at, updated_at)
		SELECT id, id, 'Personal', COALESCE(NULLIF(json_extract(prefs, '$.currency'), ''), 'CNY'), created_at, created_at FROM users;
	INSERT INTO ledger_members (ledger_id, user_id, role, created_at) SELECT id, id, 'owner', created_at FROM users;

	CREATE TABLE options_new (
		id        INTEGER PRIMARY KEY,
		ledger_id INTEGER NOT NULL REFERENCES ledgers(id) ON DELETE CASCADE,
		kind      TEXT NOT NULL CHECK (kind IN ('type', 'card')),
		name      TEXT NOT NULL COLLATE NOCASE,
		color     TEXT NOT NULL DEFAULT 'gray',
		position  INTEGER NOT NULL DEFAULT 0,
		UNIQUE (ledger_id, kind, name)
	);
	INSERT INTO options_new (id, ledger_id, kind, name, color, position) SELECT id, user_id, kind, name, color, position FROM options;
	DROP TABLE options;
	ALTER TABLE options_new RENAME TO options;

	CREATE TABLE entries_new (
		id         INTEGER PRIMARY KEY,
		ledger_id  INTEGER NOT NULL REFERENCES ledgers(id) ON DELETE CASCADE,
		name       TEXT NOT NULL,
		type       TEXT NOT NULL DEFAULT '' COLLATE NOCASE,
		amount     INTEGER NOT NULL,
		date       TEXT NOT NULL,
		card       TEXT NOT NULL DEFAULT '' COLLATE NOCASE,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	);
	INSERT INTO entries_new (id, ledger_id, name, type, amount, date, card, created_at, updated_at)
		SELECT id, user_id, name, type, amount, date, card, created_at, updated_at FROM entries;
	DROP TABLE entries;
	ALTER TABLE entries_new RENAME TO entries;
	CREATE INDEX entries_ledger_date ON entries(ledger_id, date);`,

	// 3: what an entry paid in another currency was: its amount there (in
	// cents) and the currency; the entry's amount is in the ledger's.
	`ALTER TABLE entries ADD COLUMN orig_amount INTEGER;
	ALTER TABLE entries ADD COLUMN orig_currency TEXT NOT NULL DEFAULT '';`,

	// 4: each entry's history: who created or changed it, how (the app, the
	// agent, MCP), when, and what changed, from what to what.
	`CREATE TABLE entry_events (
		id         INTEGER PRIMARY KEY,
		entry_id   INTEGER NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
		user_id    INTEGER REFERENCES users(id) ON DELETE SET NULL,
		via        TEXT NOT NULL DEFAULT '',
		action     TEXT NOT NULL,
		changes    TEXT NOT NULL DEFAULT '{}',
		created_at TEXT NOT NULL
	);
	CREATE INDEX entry_events_entry ON entry_events(entry_id, id);`,

	// 5: names are unique (ignoring case), so the history can go by them; a
	// name already shared keeps its first holder, and the others get their
	// account number after it: "Sam (7)".
	`UPDATE users SET name = name || ' (' || id || ')'
		WHERE name <> '' AND id NOT IN (SELECT MIN(id) FROM users WHERE name <> '' GROUP BY lower(name));
	CREATE UNIQUE INDEX users_name ON users(name COLLATE NOCASE) WHERE name <> '';`,

	// 6: notifications. A user's channels (a webhook, Slack, …), each with
	// its address and, sealed, any headers to send (they often hold a token);
	// and, for each ledger, the reports a member wants of it, when, and the
	// channels they go to, with the day each last went out.
	`CREATE TABLE channels (
		id             INTEGER PRIMARY KEY,
		user_id        INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		kind           TEXT NOT NULL,
		name           TEXT NOT NULL,
		url            TEXT NOT NULL,
		sealed_headers BLOB,
		last_at        TEXT NOT NULL DEFAULT '',
		last_error     TEXT NOT NULL DEFAULT '',
		created_at     TEXT NOT NULL
	);
	CREATE INDEX channels_user ON channels(user_id);
	CREATE TABLE ledger_reports (
		ledger_id    INTEGER NOT NULL REFERENCES ledgers(id) ON DELETE CASCADE,
		user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		daily        INTEGER NOT NULL DEFAULT 0,
		weekly       INTEGER NOT NULL DEFAULT 0,
		monthly      INTEGER NOT NULL DEFAULT 0,
		time         TEXT NOT NULL DEFAULT '09:00',
		tz           TEXT NOT NULL DEFAULT '',
		language     TEXT NOT NULL DEFAULT '',
		ai           INTEGER NOT NULL DEFAULT 1,
		daily_sent   TEXT NOT NULL DEFAULT '',
		weekly_sent  TEXT NOT NULL DEFAULT '',
		monthly_sent TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (ledger_id, user_id)
	);
	CREATE TABLE ledger_report_channels (
		ledger_id  INTEGER NOT NULL,
		user_id    INTEGER NOT NULL,
		channel_id INTEGER NOT NULL REFERENCES channels(id) ON DELETE CASCADE,
		PRIMARY KEY (ledger_id, user_id, channel_id),
		FOREIGN KEY (ledger_id, user_id) REFERENCES ledger_reports(ledger_id, user_id) ON DELETE CASCADE
	);`,

	// 7: settings of the server's own, by name, such as the address people
	// last reached it at (for links in the reports it sends).
	`CREATE TABLE server_settings (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);`,

	// 8: subscriptions. Each renews every so many days, weeks, months or
	// years, on its anchor day (a month without it: its last day); the next
	// renewal is kept, and confirmed (or skipped) when it comes. Its amount
	// is in its own currency. A renewal records what was paid, and the entry
	// it added, if any: one paid from a balance adds none. And the members'
	// reminders of a ledger's renewals, sent with its reports.
	`CREATE TABLE subscriptions (
		id         INTEGER PRIMARY KEY,
		ledger_id  INTEGER NOT NULL REFERENCES ledgers(id) ON DELETE CASCADE,
		name       TEXT NOT NULL,
		amount     INTEGER NOT NULL,
		currency   TEXT NOT NULL,
		type       TEXT NOT NULL DEFAULT '' COLLATE NOCASE,
		card       TEXT NOT NULL DEFAULT '' COLLATE NOCASE,
		every      INTEGER NOT NULL DEFAULT 1,
		unit       TEXT NOT NULL CHECK (unit IN ('day', 'week', 'month', 'year')),
		anchor     INTEGER NOT NULL DEFAULT 0,
		next_date  TEXT NOT NULL,
		in_ledger  INTEGER NOT NULL DEFAULT 1,
		note       TEXT NOT NULL DEFAULT '',
		ended_on   TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	);
	CREATE INDEX subscriptions_ledger ON subscriptions(ledger_id, next_date);
	CREATE TABLE subscription_renewals (
		id              INTEGER PRIMARY KEY,
		subscription_id INTEGER NOT NULL REFERENCES subscriptions(id) ON DELETE CASCADE,
		due_date        TEXT NOT NULL,
		date            TEXT NOT NULL DEFAULT '',
		amount          INTEGER,
		orig_amount     INTEGER,
		orig_currency   TEXT NOT NULL DEFAULT '',
		entry_id        INTEGER REFERENCES entries(id) ON DELETE SET NULL,
		skipped         INTEGER NOT NULL DEFAULT 0,
		prev_amount     INTEGER NOT NULL,
		prev_anchor     INTEGER NOT NULL,
		created_at      TEXT NOT NULL
	);
	CREATE INDEX subscription_renewals_sub ON subscription_renewals(subscription_id, id);
	CREATE INDEX subscription_renewals_entry ON subscription_renewals(entry_id);
	ALTER TABLE ledger_reports ADD COLUMN renewals INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE ledger_reports ADD COLUMN renewal_days INTEGER NOT NULL DEFAULT 1;
	ALTER TABLE ledger_reports ADD COLUMN renewals_sent TEXT NOT NULL DEFAULT '';`,
	// Subscriptions are on or off for each ledger, by its owner, instead of
	// for each user: a ledger is off where its owner had turned them off.
	// Reminders come 3 days before a renewal unless one was asked for.
	`ALTER TABLE ledgers ADD COLUMN subscriptions_off INTEGER NOT NULL DEFAULT 0;
	UPDATE ledgers SET subscriptions_off = 1 WHERE owner_id IN (SELECT id FROM users WHERE json_extract(prefs, '$.subscriptions_off') = 1);
	UPDATE users SET prefs = json_remove(prefs, '$.subscriptions_off');
	UPDATE ledger_reports SET renewal_days = 3 WHERE renewals = 0 AND renewal_days = 1;`,
	// When a subscription started, as the user said: "" for one added
	// before, or not known.
	`ALTER TABLE subscriptions ADD COLUMN started_on TEXT NOT NULL DEFAULT '';`,
	// Each subscription's history, as an entry's: who did what, through
	// what, and when. Those added before start with their next step.
	`CREATE TABLE subscription_events (
		id              INTEGER PRIMARY KEY,
		subscription_id INTEGER NOT NULL REFERENCES subscriptions(id) ON DELETE CASCADE,
		user_id         INTEGER REFERENCES users(id) ON DELETE SET NULL,
		via             TEXT NOT NULL DEFAULT '',
		action          TEXT NOT NULL,
		changes         TEXT NOT NULL DEFAULT '{}',
		created_at      TEXT NOT NULL
	);
	CREATE INDEX subscription_events_subscription ON subscription_events(subscription_id, id);`,
	// Entries deleted (or refunded in full), kept a while to be brought
	// back as they were: their id, their history, the renewal that added
	// them. Keyed by the entry's id.
	`CREATE TABLE deleted_entries (
		id         INTEGER PRIMARY KEY,
		ledger_id  INTEGER NOT NULL REFERENCES ledgers(id) ON DELETE CASCADE,
		entry      TEXT NOT NULL,
		events     TEXT NOT NULL DEFAULT '[]',
		renewal_id INTEGER,
		reason     TEXT NOT NULL,
		user_id    INTEGER REFERENCES users(id) ON DELETE SET NULL,
		via        TEXT NOT NULL DEFAULT '',
		deleted_at TEXT NOT NULL
	);
	CREATE INDEX deleted_entries_at ON deleted_entries(deleted_at);`,
	// A renewal's note, such as why what it came to was put right.
	`ALTER TABLE subscription_renewals ADD COLUMN note TEXT NOT NULL DEFAULT '';`,
	// The renewal that went with a deleted entry (one refunded in full, or
	// deleted, takes its renewal with it), as it was, to come back with it.
	`ALTER TABLE deleted_entries ADD COLUMN renewal TEXT NOT NULL DEFAULT '';`,
	// What was paid back of a renewal, in part: its amount (and its entry's)
	// is what's left.
	`ALTER TABLE subscription_renewals ADD COLUMN refunded INTEGER NOT NULL DEFAULT 0;`,
	// An extra cost of a renewal, paid another way than it: a row of its
	// own beside it (which renewal's), no renewal itself.
	`ALTER TABLE subscription_renewals ADD COLUMN extra_of INTEGER;`,
	// A renewal paid from a balance refunded in full, as it was, to be
	// brought back (it has no entry to come back with).
	`CREATE TABLE deleted_renewals (
		id              INTEGER PRIMARY KEY,
		ledger_id       INTEGER NOT NULL REFERENCES ledgers(id) ON DELETE CASCADE,
		subscription_id INTEGER NOT NULL,
		renewal         TEXT NOT NULL,
		deleted_at      TEXT NOT NULL
	);`,
	// An agent conversation shared with the members of a ledger, to read: the
	// link's own id (a new one each time it's shared), and the ledger.
	`ALTER TABLE agent_chats ADD COLUMN share_id TEXT;
	ALTER TABLE agent_chats ADD COLUMN share_ledger INTEGER REFERENCES ledgers(id) ON DELETE SET NULL;
	CREATE UNIQUE INDEX agent_chats_share ON agent_chats(share_id) WHERE share_id IS NOT NULL;`,
	// What's kept to bring back, keyed by ledger as well as id: SQLite gives a
	// deleted entry's (or renewal's) id to the next one made, perhaps in
	// another ledger, whose own delete then took the place of what was kept.
	`CREATE TABLE deleted_entries_by_ledger (
		id         INTEGER NOT NULL,
		ledger_id  INTEGER NOT NULL REFERENCES ledgers(id) ON DELETE CASCADE,
		entry      TEXT NOT NULL,
		events     TEXT NOT NULL DEFAULT '[]',
		renewal_id INTEGER,
		reason     TEXT NOT NULL,
		user_id    INTEGER REFERENCES users(id) ON DELETE SET NULL,
		via        TEXT NOT NULL DEFAULT '',
		deleted_at TEXT NOT NULL,
		renewal    TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (ledger_id, id)
	);
	INSERT INTO deleted_entries_by_ledger (id, ledger_id, entry, events, renewal_id, reason, user_id, via, deleted_at, renewal)
		SELECT id, ledger_id, entry, events, renewal_id, reason, user_id, via, deleted_at, renewal FROM deleted_entries;
	DROP TABLE deleted_entries;
	ALTER TABLE deleted_entries_by_ledger RENAME TO deleted_entries;
	CREATE INDEX deleted_entries_at ON deleted_entries(deleted_at);
	CREATE TABLE deleted_renewals_by_ledger (
		id              INTEGER NOT NULL,
		ledger_id       INTEGER NOT NULL REFERENCES ledgers(id) ON DELETE CASCADE,
		subscription_id INTEGER NOT NULL,
		renewal         TEXT NOT NULL,
		deleted_at      TEXT NOT NULL,
		PRIMARY KEY (ledger_id, id)
	);
	INSERT INTO deleted_renewals_by_ledger (id, ledger_id, subscription_id, renewal, deleted_at)
		SELECT id, ledger_id, subscription_id, renewal, deleted_at FROM deleted_renewals;
	DROP TABLE deleted_renewals;
	ALTER TABLE deleted_renewals_by_ledger RENAME TO deleted_renewals;`,
	// Saved AI models, a JSON list: while NULL, the setups by service in
	// providers are read as the saved models (see loadModel).
	`ALTER TABLE model_settings ADD COLUMN models TEXT;`,
	// The saved model a conversation was last continued with ('' for the
	// default).
	`ALTER TABLE agent_chats ADD COLUMN model TEXT NOT NULL DEFAULT '';`,
}

func (s *Store) migrate(ctx context.Context) error {
	var version int
	if err := s.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	for i := version; i < len(migrations); i++ {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
