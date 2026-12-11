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

// noFK migrations run with foreign keys off, to rebuild a table other tables reference
// (SQLite's 12-step ALTER procedure); foreign_key_check must pass before they commit.
var noFK = map[int]bool{15: true}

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
	// Plan first (2026-12-10): Claude's first run on an issue only posts a plan (any
	// schema change, plus its open questions). Each becomes a plan_items row that Harshit
	// answers on Telegram before Claude builds.
	// - requests gets the states planning and awaiting_harshit. Its CHECK can't change in
	//   place, and other tables reference it, so it's rebuilt with foreign keys off: same
	//   columns plus plan_comment_id (the newest plan comment handled) and schema_approved
	//   (Harshit's ✅ on the plan's schema change; a PR changing migrations without it is
	//   held for /approve). Every row is copied with its id, and the id sequence kept.
	// - confirmations is rebuilt as in 13 to allow the plan_answer kind.
	{15, `CREATE TABLE requests_new (
		id                 INTEGER PRIMARY KEY AUTOINCREMENT,
		state              TEXT NOT NULL CHECK (state IN ('draft','spec_pending_ok','queued','planning','awaiting_harshit',
		                                                'building','demo_sent','shipping','releasing','released','cancelled')),
		created_by         INTEGER NOT NULL REFERENCES users(id),
		title              TEXT NOT NULL DEFAULT '',
		spec_version       INTEGER NOT NULL DEFAULT 0,
		issue_number       INTEGER,
		issue_url          TEXT NOT NULL DEFAULT '',
		queued_at          INTEGER,
		created_at         INTEGER NOT NULL,
		updated_at         INTEGER NOT NULL,
		closed_at          INTEGER,
		pr_number          INTEGER NOT NULL DEFAULT 0,
		pr_url             TEXT NOT NULL DEFAULT '',
		head_sha           TEXT NOT NULL DEFAULT '',
		ci_fix_attempts    INTEGER NOT NULL DEFAULT 0,
		stalled            TEXT NOT NULL DEFAULT '',
		admin_approved_sha TEXT NOT NULL DEFAULT '',
		ship_sha           TEXT NOT NULL DEFAULT '',
		merge_sha          TEXT NOT NULL DEFAULT '',
		tag                TEXT NOT NULL DEFAULT '',
		release_url        TEXT NOT NULL DEFAULT '',
		seen_comment_id    INTEGER NOT NULL DEFAULT 0,
		plan_comment_id    INTEGER NOT NULL DEFAULT 0,
		schema_approved    INTEGER NOT NULL DEFAULT 0
	);
	INSERT INTO requests_new (id, state, created_by, title, spec_version, issue_number, issue_url, queued_at, created_at, updated_at,
		closed_at, pr_number, pr_url, head_sha, ci_fix_attempts, stalled, admin_approved_sha, ship_sha, merge_sha, tag, release_url, seen_comment_id)
		SELECT id, state, created_by, title, spec_version, issue_number, issue_url, queued_at, created_at, updated_at,
		closed_at, pr_number, pr_url, head_sha, ci_fix_attempts, stalled, admin_approved_sha, ship_sha, merge_sha, tag, release_url, seen_comment_id
		FROM requests;
	DELETE FROM sqlite_sequence WHERE name = 'requests_new';
	INSERT INTO sqlite_sequence(name, seq) SELECT 'requests_new', seq FROM sqlite_sequence WHERE name = 'requests';
	DROP TABLE requests;
	ALTER TABLE requests_new RENAME TO requests;
	CREATE INDEX requests_state ON requests(state);
	CREATE TABLE plan_items (
		id              INTEGER PRIMARY KEY AUTOINCREMENT,
		request_id      INTEGER NOT NULL REFERENCES requests(id),
		plan_comment_id INTEGER NOT NULL,
		n               INTEGER NOT NULL,
		kind            TEXT NOT NULL CHECK (kind IN ('schema','question')),
		text            TEXT NOT NULL,
		options         TEXT NOT NULL DEFAULT '[]',
		recommended     INTEGER NOT NULL DEFAULT -1,
		tg_chat_id      INTEGER NOT NULL DEFAULT 0,
		tg_message_id   INTEGER NOT NULL DEFAULT 0,
		answer          TEXT NOT NULL DEFAULT '',
		approved        INTEGER NOT NULL DEFAULT 0,
		answered_at     INTEGER,
		UNIQUE (request_id, plan_comment_id, n)
	);
	CREATE INDEX plan_items_message ON plan_items(tg_chat_id, tg_message_id);
	CREATE TABLE confirmations_new (
		token         TEXT PRIMARY KEY,
		request_id    INTEGER NOT NULL REFERENCES requests(id),
		kind          TEXT NOT NULL CHECK (kind IN ('spec_ok','spec_more','spec_change','ship_ok','ship_change','cancel_ok','cancel_no','plan_answer')),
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
	// Plan tuning (2026-12-11): Claude lists the calls it made itself as assumptions in the
	// plan's header message; Harshit's replies to that message are kept as notes for the
	// build comment. plan_header_msg is that message's Telegram ID (in the admin's chat).
	{16, `ALTER TABLE requests ADD COLUMN plan_notes TEXT NOT NULL DEFAULT '';
	ALTER TABLE requests ADD COLUMN plan_header_msg INTEGER NOT NULL DEFAULT 0;`},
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
		if err := apply(ctx, db, m); err != nil {
			return err
		}
	}
	return nil
}

// apply runs one migration in a transaction on one connection (PRAGMA foreign_keys is
// per connection and can't change inside a transaction).
func apply(ctx context.Context, db *sql.DB, m migration) (err error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if noFK[m.id] {
		var fk int
		if err := conn.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
			return err
		}
		defer func() {
			if _, rerr := conn.ExecContext(context.WithoutCancel(ctx), fmt.Sprintf(`PRAGMA foreign_keys = %d`, fk)); rerr != nil && err == nil {
				err = rerr
			}
		}()
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, m.sql); err != nil {
		tx.Rollback()
		return fmt.Errorf("migration %d: %w", m.id, err)
	}
	if noFK[m.id] {
		rows, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
		if err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: foreign key check: %w", m.id, err)
		}
		bad := rows.Next()
		rows.Close()
		if bad {
			tx.Rollback()
			return fmt.Errorf("migration %d: leaves broken foreign keys", m.id)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(id, applied_at) VALUES (?, strftime('%s','now')*1000)`, m.id); err != nil {
		tx.Rollback()
		return fmt.Errorf("record migration %d: %w", m.id, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration %d: %w", m.id, err)
	}
	return nil
}
