// Package store is the bot's SQLite persistence: users, the inbox (every external
// input, deduped), the outbox (every side effect, idempotent, retried), messages,
// the audit log, and settings.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite" // pure-Go driver, same as gopal-v2 (no CGO)
)

// execer is satisfied by both *sql.DB and *sql.Tx, so every query method works
// inside or outside a transaction.
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type Store struct {
	db  *sql.DB
	Now func() time.Time // injectable clock for tests
}

// Open opens (creating if needed) the database at path and applies migrations.
// Use ":memory:" in tests.
func Open(ctx context.Context, path string) (*Store, error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, err
		}
	}
	dsn := path + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One connection: SQLite has a single writer anyway, and ":memory:" databases are
	// per-connection. Volume is two users; throughput is not a concern.
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, err
	}
	if err := migrate(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, Now: time.Now}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Ping checks the database answers (the webhook server's /healthz).
func (s *Store) Ping(ctx context.Context) error {
	var one int
	return s.db.QueryRowContext(ctx, `SELECT 1`).Scan(&one)
}

// Q returns query methods bound to the plain connection (each call auto-commits).
func (s *Store) Q() *Q { return &Q{ex: s.db, now: s.Now} }

// Tx runs fn in one transaction: all of fn's writes commit together or not at all.
func (s *Store) Tx(ctx context.Context, fn func(q *Q) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(&Q{ex: tx, now: s.Now}); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// Q holds the query methods.
type Q struct {
	ex  execer
	now func() time.Time
}

func (q *Q) ms() int64 { return q.now().UnixMilli() }

// ---- users ----

type User struct {
	ID       int64
	TgUserID int64
	Role     string
	Name     string
}

func (q *Q) UpsertUser(ctx context.Context, tgUserID int64, role, name string) (User, error) {
	_, err := q.ex.ExecContext(ctx, `INSERT INTO users(tg_user_id, role, name, created_at) VALUES (?,?,?,?)
		ON CONFLICT(tg_user_id) DO UPDATE SET role = excluded.role,
			name = CASE WHEN excluded.name <> '' THEN excluded.name ELSE users.name END`,
		tgUserID, role, name, q.ms())
	if err != nil {
		return User{}, err
	}
	return q.UserByTgID(ctx, tgUserID)
}

// UserByTgID returns sql.ErrNoRows (wrapped) when the user is not allowlisted.
func (q *Q) UserByID(ctx context.Context, id int64) (User, error) {
	var u User
	err := q.ex.QueryRowContext(ctx, `SELECT id, tg_user_id, role, name FROM users WHERE id = ?`, id).
		Scan(&u.ID, &u.TgUserID, &u.Role, &u.Name)
	return u, err
}

func (q *Q) UserByTgID(ctx context.Context, tgUserID int64) (User, error) {
	var u User
	err := q.ex.QueryRowContext(ctx, `SELECT id, tg_user_id, role, name FROM users WHERE tg_user_id = ?`, tgUserID).
		Scan(&u.ID, &u.TgUserID, &u.Role, &u.Name)
	return u, err
}

// ---- inbox ----

type InboxItem struct {
	ID        int64
	Source    string
	DedupeKey string
	Payload   []byte
	Attempts  int
}

// InboxAdd stores an input once. inserted is false when dedupeKey was already seen.
func (q *Q) InboxAdd(ctx context.Context, source, dedupeKey string, payload []byte) (inserted bool, err error) {
	res, err := q.ex.ExecContext(ctx, `INSERT INTO inbox(source, dedupe_key, payload, received_at) VALUES (?,?,?,?)
		ON CONFLICT(dedupe_key) DO NOTHING`, source, dedupeKey, payload, q.ms())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// InboxPending returns unprocessed items in arrival order.
func (q *Q) InboxPending(ctx context.Context, limit int) ([]InboxItem, error) {
	rows, err := q.ex.QueryContext(ctx, `SELECT id, source, dedupe_key, payload, attempts FROM inbox
		WHERE processed_at IS NULL ORDER BY id LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []InboxItem
	for rows.Next() {
		var it InboxItem
		if err := rows.Scan(&it.ID, &it.Source, &it.DedupeKey, &it.Payload, &it.Attempts); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (q *Q) InboxDone(ctx context.Context, id int64) error {
	_, err := q.ex.ExecContext(ctx, `UPDATE inbox SET processed_at = ? WHERE id = ?`, q.ms(), id)
	return err
}

// InboxFailed records a processing failure. After maxAttempts the item is parked
// (processed_at set, error kept) so one poison input can't block the queue forever.
func (q *Q) InboxFailed(ctx context.Context, id int64, cause error, maxAttempts int) (parked bool, err error) {
	var attempts int
	if err := q.ex.QueryRowContext(ctx, `UPDATE inbox SET attempts = attempts + 1, error = ? WHERE id = ? RETURNING attempts`,
		cause.Error(), id).Scan(&attempts); err != nil {
		return false, err
	}
	if attempts < maxAttempts {
		return false, nil
	}
	_, err = q.ex.ExecContext(ctx, `UPDATE inbox SET processed_at = ? WHERE id = ?`, q.ms(), id)
	return true, err
}

// ---- outbox ----

type OutboxItem struct {
	ID       int64
	Key      string
	Kind     string
	Payload  []byte
	Attempts int
}

// OutboxEnqueue schedules a side effect to run as soon as possible. inserted is false
// when the idempotency key already exists (the effect was already scheduled).
func (q *Q) OutboxEnqueue(ctx context.Context, key, kind string, payload []byte) (inserted bool, err error) {
	return q.OutboxEnqueueAt(ctx, key, kind, payload, time.Time{})
}

// OutboxEnqueueAt is OutboxEnqueue with a not-before time (zero = now).
func (q *Q) OutboxEnqueueAt(ctx context.Context, key, kind string, payload []byte, at time.Time) (inserted bool, err error) {
	now := q.ms()
	next := now
	if !at.IsZero() && at.UnixMilli() > now {
		next = at.UnixMilli()
	}
	res, err := q.ex.ExecContext(ctx, `INSERT INTO outbox(idempotency_key, kind, payload, next_attempt_at, created_at)
		VALUES (?,?,?,?,?) ON CONFLICT(idempotency_key) DO NOTHING`, key, kind, payload, next, now)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// OutboxDue returns pending effects whose next attempt time has come.
func (q *Q) OutboxDue(ctx context.Context, limit int) ([]OutboxItem, error) {
	rows, err := q.ex.QueryContext(ctx, `SELECT id, idempotency_key, kind, payload, attempts FROM outbox
		WHERE status = 'pending' AND next_attempt_at <= ? ORDER BY id LIMIT ?`, q.ms(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OutboxItem
	for rows.Next() {
		var it OutboxItem
		if err := rows.Scan(&it.ID, &it.Key, &it.Kind, &it.Payload, &it.Attempts); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func (q *Q) OutboxDone(ctx context.Context, id int64, result []byte) error {
	_, err := q.ex.ExecContext(ctx, `UPDATE outbox SET status = 'done', attempts = attempts + 1, result = ?, done_at = ?, last_error = NULL
		WHERE id = ?`, result, q.ms(), id)
	return err
}

func (q *Q) OutboxRetry(ctx context.Context, id int64, next time.Time, cause error) error {
	_, err := q.ex.ExecContext(ctx, `UPDATE outbox SET attempts = attempts + 1, next_attempt_at = ?, last_error = ? WHERE id = ?`,
		next.UnixMilli(), cause.Error(), id)
	return err
}

func (q *Q) OutboxDead(ctx context.Context, id int64, cause error) error {
	_, err := q.ex.ExecContext(ctx, `UPDATE outbox SET status = 'dead', attempts = attempts + 1, last_error = ?, done_at = ? WHERE id = ?`,
		cause.Error(), q.ms(), id)
	return err
}

// OutboxStatus is mainly for tests and /status: status, attempts, last_error.
func (q *Q) OutboxStatus(ctx context.Context, key string) (status string, attempts int, lastErr string, err error) {
	var le sql.NullString
	err = q.ex.QueryRowContext(ctx, `SELECT status, attempts, last_error FROM outbox WHERE idempotency_key = ?`, key).
		Scan(&status, &attempts, &le)
	return status, attempts, le.String, err
}

// ---- messages ----

type Message struct {
	ID          int64 // set on read
	UserID      int64
	Direction   string // in | out
	TgChatID    int64
	TgMessageID int64 // 0 = unknown
	Kind        string
	Text        string // for voice: the transcript (empty until transcribed)
	FileID      string // Telegram file_id of a voice note, photo or document
	VoiceSecs   int
	Lang        string // detected language of a transcript (hi-IN, en-IN, …)
	MediaID     int64  // media.id once a photo/document is fetched (0 = none)
	MediaStatus string // "" | pending | ready | failed | unsupported
	MediaName   string // document file name, or why it couldn't be read
	At          time.Time // created_at; set on read
}

// AddMessage logs a message and returns its row id.
func (q *Q) AddMessage(ctx context.Context, m Message) (int64, error) {
	var msgID any
	if m.TgMessageID != 0 {
		msgID = m.TgMessageID
	}
	var mediaID any
	if m.MediaID != 0 {
		mediaID = m.MediaID
	}
	res, err := q.ex.ExecContext(ctx, `INSERT INTO messages(user_id, direction, tg_chat_id, tg_message_id, kind, text,
		tg_file_id, voice_seconds, lang, media_id, media_status, media_name, created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		m.UserID, m.Direction, m.TgChatID, msgID, m.Kind, m.Text, m.FileID, m.VoiceSecs, m.Lang, mediaID, m.MediaStatus, m.MediaName, q.ms())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// MessagesAfter returns the user's messages with id > afterID, oldest first.
func (q *Q) MessagesAfter(ctx context.Context, userID, afterID int64) ([]Message, error) {
	rows, err := q.ex.QueryContext(ctx, `SELECT `+msgCols+` FROM messages WHERE user_id = ? AND id > ? ORDER BY id`, userID, afterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Message
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

const msgCols = `id, user_id, direction, tg_chat_id, COALESCE(tg_message_id,0), kind, text, tg_file_id, voice_seconds, lang,
	COALESCE(media_id,0), media_status, media_name, created_at`

func scanMessage(r interface{ Scan(...any) error }) (Message, error) {
	var m Message
	var at int64
	err := r.Scan(&m.ID, &m.UserID, &m.Direction, &m.TgChatID, &m.TgMessageID, &m.Kind, &m.Text, &m.FileID, &m.VoiceSecs, &m.Lang,
		&m.MediaID, &m.MediaStatus, &m.MediaName, &at)
	m.At = time.UnixMilli(at)
	return m, err
}

// MessageByID returns one message.
func (q *Q) MessageByID(ctx context.Context, id int64) (Message, error) {
	return scanMessage(q.ex.QueryRowContext(ctx, `SELECT `+msgCols+` FROM messages WHERE id = ?`, id))
}

// SetTranscript stores a voice note's transcript as its text.
func (q *Q) SetTranscript(ctx context.Context, id int64, text, lang string) error {
	_, err := q.ex.ExecContext(ctx, `UPDATE messages SET text = ?, lang = ? WHERE id = ?`, text, lang, id)
	return err
}

// LatestAnswerableInbound is the id of the user's newest incoming message the agent
// can answer: text, a voice note that has been transcribed, or a photo/document that
// has been fetched (or found unreadable) (0 if none). Used to decide whether an agent
// job has been superseded by a newer one (whose job will see this message in its history).
func (q *Q) LatestAnswerableInbound(ctx context.Context, userID int64) (int64, error) {
	var id sql.NullInt64
	err := q.ex.QueryRowContext(ctx, `SELECT MAX(id) FROM messages WHERE user_id = ? AND direction = 'in'
		AND ((kind IN ('text','voice') AND text <> '')
		  OR (kind IN ('photo','document') AND media_status IN ('ready','failed','unsupported')))`, userID).Scan(&id)
	return id.Int64, err
}

// SetMessageMedia records the outcome of fetching a message's photo/document.
func (q *Q) SetMessageMedia(ctx context.Context, id, mediaID int64, status, name string) error {
	var mid any
	if mediaID != 0 {
		mid = mediaID
	}
	_, err := q.ex.ExecContext(ctx, `UPDATE messages SET media_id = ?, media_status = ?,
		media_name = CASE WHEN ? <> '' THEN ? ELSE media_name END WHERE id = ?`, mid, status, name, name, id)
	return err
}

// ---- media ----

type Media struct {
	ID        int64
	SHA256    string
	Kind      string // image | pdf | sheet | text
	Mime      string
	FileName  string
	Bytes     int64
	Pages     int
	LocalPath string // relative to the media directory
}

const mediaCols = `id, sha256, kind, mime, file_name, bytes, pages, local_path`

func scanMedia(r interface{ Scan(...any) error }) (Media, error) {
	var m Media
	err := r.Scan(&m.ID, &m.SHA256, &m.Kind, &m.Mime, &m.FileName, &m.Bytes, &m.Pages, &m.LocalPath)
	return m, err
}

// MediaBySHA returns the media row for a file hash (sql.ErrNoRows if none).
func (q *Q) MediaBySHA(ctx context.Context, sha string) (Media, error) {
	return scanMedia(q.ex.QueryRowContext(ctx, `SELECT `+mediaCols+` FROM media WHERE sha256 = ?`, sha))
}

func (q *Q) MediaByID(ctx context.Context, id int64) (Media, error) {
	return scanMedia(q.ex.QueryRowContext(ctx, `SELECT `+mediaCols+` FROM media WHERE id = ?`, id))
}

// AddMedia inserts a media row, or returns the existing one with the same sha256.
func (q *Q) AddMedia(ctx context.Context, m Media) (Media, error) {
	_, err := q.ex.ExecContext(ctx, `INSERT INTO media(sha256, kind, mime, file_name, bytes, pages, local_path, created_at)
		VALUES (?,?,?,?,?,?,?,?) ON CONFLICT(sha256) DO NOTHING`, m.SHA256, m.Kind, m.Mime, m.FileName, m.Bytes, m.Pages, m.LocalPath, q.ms())
	if err != nil {
		return Media{}, err
	}
	return q.MediaBySHA(ctx, m.SHA256)
}

// ---- summaries ----

// LatestSummary returns the newest summary for a user ("" and 0 if none).
func (q *Q) LatestSummary(ctx context.Context, userID int64) (text string, uptoID int64, err error) {
	err = q.ex.QueryRowContext(ctx, `SELECT text, upto_message_id FROM summaries WHERE user_id = ? ORDER BY id DESC LIMIT 1`, userID).
		Scan(&text, &uptoID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, nil
	}
	return text, uptoID, err
}

func (q *Q) AddSummary(ctx context.Context, userID, uptoID int64, text string) error {
	_, err := q.ex.ExecContext(ctx, `INSERT INTO summaries(user_id, upto_message_id, text, created_at) VALUES (?,?,?,?)`,
		userID, uptoID, text, q.ms())
	return err
}

// ---- llm usage ----

type LLMUsage struct {
	Route        string
	Model        string
	UserID       int64 // 0 = none
	MessageID    string
	InputTokens  int64
	OutputTokens int64
	CacheRead    int64
	CacheWrite   int64
	CostUSD      float64
}

func (q *Q) AddUsage(ctx context.Context, u LLMUsage) error {
	var uid any
	if u.UserID != 0 {
		uid = u.UserID
	}
	_, err := q.ex.ExecContext(ctx, `INSERT INTO llm_usage(at, route, model, user_id, message_id, input_tokens, output_tokens,
		cache_read, cache_write, cost_usd_est) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		q.ms(), u.Route, u.Model, uid, u.MessageID, u.InputTokens, u.OutputTokens, u.CacheRead, u.CacheWrite, u.CostUSD)
	return err
}

// UsageSince sums tokens and estimated cost since t (for /usage and the daily cap).
func (q *Q) UsageSince(ctx context.Context, t time.Time) (calls int, tokens int64, costUSD float64, err error) {
	err = q.ex.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(input_tokens+output_tokens+cache_read+cache_write),0),
		COALESCE(SUM(cost_usd_est),0) FROM llm_usage WHERE at >= ?`, t.UnixMilli()).Scan(&calls, &tokens, &costUSD)
	return
}

// ---- events (audit) ----

func (q *Q) AddEvent(ctx context.Context, actor, kind, detailJSON string) error {
	if detailJSON == "" {
		detailJSON = "{}"
	}
	_, err := q.ex.ExecContext(ctx, `INSERT INTO events(actor, kind, detail, at) VALUES (?,?,?,?)`, actor, kind, detailJSON, q.ms())
	return err
}

// ---- settings ----

// Setting returns ("", false, nil) when the key is unset.
func (q *Q) Setting(ctx context.Context, key string) (string, bool, error) {
	var v string
	err := q.ex.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return v, err == nil, err
}

// InstanceID is this database's random ID (migration 14), used to tell this bot's
// GitHub issues apart from those of a bot with another database.
func (q *Q) InstanceID(ctx context.Context) (string, error) {
	v, ok, err := q.Setting(ctx, "instance_id")
	if err == nil && (!ok || v == "") {
		err = errors.New("instance_id missing from settings (migration 14)")
	}
	return v, err
}

func (q *Q) SetSetting(ctx context.Context, key, value string) error {
	_, err := q.ex.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES (?,?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// Count is a small helper for tests and diagnostics; table must be a fixed literal.
func (q *Q) Count(ctx context.Context, table string) (int, error) {
	switch table {
	case "users", "inbox", "outbox", "messages", "events", "settings", "llm_usage", "summaries", "media", "requests", "spec_versions", "confirmations", "demos":
	default:
		return 0, fmt.Errorf("unknown table %q", table)
	}
	var n int
	err := q.ex.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&n)
	return n, err
}
