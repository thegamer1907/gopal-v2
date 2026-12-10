package store

import (
	"context"
	"database/sql"
	"fmt"
)

// migration is one ordered, forward-only schema change, applied at most once
// (tracked in schema_migrations). Same policy as gopal-v2's internal/db: append
// additive changes here; a breaking change (rename/retype/drop) needs a real
// hand-written migration that transforms existing rows. Keep bot/docs/DESIGN.md §6
// in sync. Timestamps are Unix milliseconds (INTEGER).
type migration struct {
	id  int
	sql string
}

var migrations = []migration{
	// Allowlisted Telegram users. Exactly two rows in practice: client + admin.
	{1, `CREATE TABLE users (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		tg_user_id INTEGER NOT NULL UNIQUE,
		role       TEXT NOT NULL CHECK (role IN ('client','admin')),
		name       TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL
	);`},
	// Every external input lands here first; dedupe_key makes redelivery a no-op
	// (tg:<update_id>, gh:<delivery id>, timer:…). processed_at NULL = still to do.
	{2, `CREATE TABLE inbox (
		id           INTEGER PRIMARY KEY AUTOINCREMENT,
		source       TEXT NOT NULL CHECK (source IN ('telegram','github','timer','admin')),
		dedupe_key   TEXT NOT NULL UNIQUE,
		payload      BLOB NOT NULL,
		received_at  INTEGER NOT NULL,
		processed_at INTEGER,
		attempts     INTEGER NOT NULL DEFAULT 0,
		error        TEXT
	);
	CREATE INDEX inbox_pending ON inbox(processed_at, id);`},
	// Every side effect goes through here with an idempotency key, executed with
	// retry + backoff. status: pending → done | dead.
	{3, `CREATE TABLE outbox (
		id              INTEGER PRIMARY KEY AUTOINCREMENT,
		idempotency_key TEXT NOT NULL UNIQUE,
		kind            TEXT NOT NULL,
		payload         BLOB NOT NULL,
		status          TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','done','dead')),
		attempts        INTEGER NOT NULL DEFAULT 0,
		next_attempt_at INTEGER NOT NULL,
		last_error      TEXT,
		result          BLOB,
		created_at      INTEGER NOT NULL,
		done_at         INTEGER
	);
	CREATE INDEX outbox_due ON outbox(status, next_attempt_at);`},
	// Conversation log (both directions). Voice/media/request columns arrive in later
	// milestones as additive ALTERs.
	{4, `CREATE TABLE messages (
		id            INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id       INTEGER NOT NULL REFERENCES users(id),
		direction     TEXT NOT NULL CHECK (direction IN ('in','out')),
		tg_chat_id    INTEGER NOT NULL,
		tg_message_id INTEGER,
		kind          TEXT NOT NULL CHECK (kind IN ('text','voice','photo','document','buttons','system','other')),
		text          TEXT NOT NULL DEFAULT '',
		created_at    INTEGER NOT NULL
	);
	CREATE INDEX messages_user ON messages(user_id, id);`},
	// Audit log: who did what, and state transitions once requests exist.
	{5, `CREATE TABLE events (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		request_id INTEGER,
		actor      TEXT NOT NULL,
		kind       TEXT NOT NULL,
		from_state TEXT,
		to_state   TEXT,
		detail     TEXT NOT NULL DEFAULT '{}',
		at         INTEGER NOT NULL
	);`},
	{6, `CREATE TABLE settings (
		key   TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);`},
	// M2: one row per Claude API call, for cost tracking and the future daily cap.
	{7, `CREATE TABLE llm_usage (
		id            INTEGER PRIMARY KEY AUTOINCREMENT,
		at            INTEGER NOT NULL,
		route         TEXT NOT NULL,
		model         TEXT NOT NULL,
		user_id       INTEGER,
		message_id    TEXT NOT NULL DEFAULT '',
		input_tokens  INTEGER NOT NULL,
		output_tokens INTEGER NOT NULL,
		cache_read    INTEGER NOT NULL,
		cache_write   INTEGER NOT NULL,
		cost_usd_est  REAL NOT NULL
	);
	CREATE INDEX llm_usage_at ON llm_usage(at);`},
	// M2: rolling conversation summary per user; messages with id <= upto_message_id
	// are represented by the summary instead of being sent verbatim.
	{8, `CREATE TABLE summaries (
		id              INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id         INTEGER NOT NULL REFERENCES users(id),
		upto_message_id INTEGER NOT NULL,
		text            TEXT NOT NULL,
		created_at      INTEGER NOT NULL
	);
	CREATE INDEX summaries_user ON summaries(user_id, id);`},
	// M3: voice notes. text holds the transcript once speech-to-text has run.
	{9, `ALTER TABLE messages ADD COLUMN tg_file_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE messages ADD COLUMN voice_seconds INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE messages ADD COLUMN lang TEXT NOT NULL DEFAULT '';`},
	// M4: photos and documents. One media row per distinct file (sha256 of the bytes
	// downloaded from Telegram); the prepared file the agent sees lives on disk at
	// <data>/media/<local_path>. media_status on the message: pending (being fetched),
	// ready, failed (couldn't be read), unsupported (type the bot can't read).
	{10, `CREATE TABLE media (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		sha256     TEXT NOT NULL UNIQUE,
		kind       TEXT NOT NULL CHECK (kind IN ('image','pdf','sheet','text')),
		mime       TEXT NOT NULL,
		file_name  TEXT NOT NULL DEFAULT '',
		bytes      INTEGER NOT NULL,
		pages      INTEGER NOT NULL DEFAULT 0,
		local_path TEXT NOT NULL,
		github_url TEXT,
		created_at INTEGER NOT NULL
	);
	ALTER TABLE messages ADD COLUMN media_id INTEGER REFERENCES media(id);
	ALTER TABLE messages ADD COLUMN media_status TEXT NOT NULL DEFAULT '';
	ALTER TABLE messages ADD COLUMN media_name TEXT NOT NULL DEFAULT '';`},
	// M5: change requests (DESIGN §7). spec_version is the current version; each version
	// is kept. confirmations are the button tokens (callback_data), bound to a spec
	// version (later: a head SHA). The state list already includes M6's states, since
	// CHECK constraints can't be changed in place in SQLite.
	{11, `CREATE TABLE requests (
		id           INTEGER PRIMARY KEY AUTOINCREMENT,
		state        TEXT NOT NULL CHECK (state IN ('draft','spec_pending_ok','queued','building','demo_sent',
		                                          'shipping','releasing','released','cancelled')),
		created_by   INTEGER NOT NULL REFERENCES users(id),
		title        TEXT NOT NULL DEFAULT '',
		spec_version INTEGER NOT NULL DEFAULT 0,
		issue_number INTEGER,
		issue_url    TEXT NOT NULL DEFAULT '',
		queued_at    INTEGER,
		created_at   INTEGER NOT NULL,
		updated_at   INTEGER NOT NULL,
		closed_at    INTEGER
	);
	CREATE INDEX requests_state ON requests(state);
	CREATE TABLE spec_versions (
		id                  INTEGER PRIMARY KEY AUTOINCREMENT,
		request_id          INTEGER NOT NULL REFERENCES requests(id),
		version             INTEGER NOT NULL,
		spec                TEXT NOT NULL,
		readback            TEXT NOT NULL DEFAULT '',
		readback_devanagari TEXT NOT NULL DEFAULT '',
		created_at          INTEGER NOT NULL,
		UNIQUE (request_id, version)
	);
	CREATE TABLE confirmations (
		token         TEXT PRIMARY KEY,
		request_id    INTEGER NOT NULL REFERENCES requests(id),
		kind          TEXT NOT NULL CHECK (kind IN ('spec_ok','spec_change','ship_ok','ship_change','cancel_ok','cancel_no')),
		bound_to      TEXT NOT NULL,
		tg_chat_id    INTEGER NOT NULL DEFAULT 0,
		tg_message_id INTEGER NOT NULL DEFAULT 0,
		expires_at    INTEGER NOT NULL,
		used_at       INTEGER,
		used_by       INTEGER
	);
	CREATE INDEX confirmations_request ON confirmations(request_id);`},
	// M6: following a request through its PR, CI, demo, ship and release. head_sha is
	// the PR's current head; demo/ship tokens are bound to it. demos records which head
	// was shown to the client (shown at most once).
	{12, `ALTER TABLE requests ADD COLUMN pr_number INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE requests ADD COLUMN pr_url TEXT NOT NULL DEFAULT '';
	ALTER TABLE requests ADD COLUMN head_sha TEXT NOT NULL DEFAULT '';
	ALTER TABLE requests ADD COLUMN ci_fix_attempts INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE requests ADD COLUMN stalled TEXT NOT NULL DEFAULT '';
	ALTER TABLE requests ADD COLUMN admin_approved_sha TEXT NOT NULL DEFAULT '';
	ALTER TABLE requests ADD COLUMN ship_sha TEXT NOT NULL DEFAULT '';
	ALTER TABLE requests ADD COLUMN merge_sha TEXT NOT NULL DEFAULT '';
	ALTER TABLE requests ADD COLUMN tag TEXT NOT NULL DEFAULT '';
	ALTER TABLE requests ADD COLUMN release_url TEXT NOT NULL DEFAULT '';
	ALTER TABLE requests ADD COLUMN seen_comment_id INTEGER NOT NULL DEFAULT 0;
	CREATE TABLE demos (
		id         INTEGER PRIMARY KEY AUTOINCREMENT,
		request_id INTEGER NOT NULL REFERENCES requests(id),
		head_sha   TEXT NOT NULL,
		run_id     INTEGER NOT NULL,
		sent_at    INTEGER NOT NULL,
		UNIQUE (request_id, head_sha)
	);`},
	// Bundled requests (2026-12-01): the read-back gets a ➕ "add another change" button,
	// kind spec_more. SQLite can't change a CHECK in place, so the table is rebuilt with
	// the same columns and every row copied. Nothing references confirmations, so the
	// drop is safe with foreign keys on.
	{13, `CREATE TABLE confirmations_new (
		token         TEXT PRIMARY KEY,
		request_id    INTEGER NOT NULL REFERENCES requests(id),
		kind          TEXT NOT NULL CHECK (kind IN ('spec_ok','spec_more','spec_change','ship_ok','ship_change','cancel_ok','cancel_no')),
		bound_to      TEXT NOT NULL,
		tg_chat_id    INTEGER NOT NULL DEFAULT 0,
		tg_message_id INTEGER NOT NULL DEFAULT 0,
		expires_at    INTEGER NOT NULL,
		used_at       INTEGER,
		used_by       INTEGER
	);
	INSERT INTO confirmations_new (token, request_id, kind, bound_to, tg_chat_id, tg_message_id, expires_at, used_at, used_by)
		SELECT token, request_id, kind, bound_to, tg_chat_id, tg_message_id, expires_at, used_at, used_by FROM confirmations;
	DROP TABLE confirmations;
	ALTER TABLE confirmations_new RENAME TO confirmations;
	CREATE INDEX confirmations_request ON confirmations(request_id);`},
	// A random ID per database, put in the hidden marker of every GitHub issue the bot
	// creates. Request numbers restart at 1 in each database (dev on the Mac, prod on the
	// server), so a marker with only the number let prod's request #1 "find" dev's old
	// issue #1 and its merged PR (2026-12-09). INSERT OR IGNORE keeps an existing ID.
	{14, `INSERT OR IGNORE INTO settings(key, value) VALUES ('instance_id', lower(hex(randomblob(6))));`},
}

func migrate(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		id INTEGER PRIMARY KEY, applied_at INTEGER NOT NULL)`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	for _, m := range migrations {
		var n int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations WHERE id = ?`, m.id).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", m.id, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(id, applied_at) VALUES (?, strftime('%s','now')*1000)`, m.id); err != nil {
			tx.Rollback()
			return fmt.Errorf("record migration %d: %w", m.id, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %d: %w", m.id, err)
		}
	}
	return nil
}
