package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// ---- requests (M5; transitions live in internal/lifecycle) ----

type Request struct {
	ID          int64
	State       string
	CreatedBy   int64 // users.id
	Title       string
	SpecVersion int
	IssueNumber int64 // 0 = no issue yet
	IssueURL    string
	QueuedAt    time.Time // zero unless queued
	CreatedAt   time.Time
	UpdatedAt   time.Time

	// M6: the build. HeadSHA is the PR's current head; demo and ship buttons bind to it.
	PRNumber         int64
	PRURL            string
	HeadSHA          string
	CIFixAttempts    int
	Stalled          string // why it's stuck and waiting on Harshit ("" = not stalled)
	AdminApprovedSHA string // /approve for a PR touching bot/ or .github/
	ShipSHA          string // the head the client tapped 🚀 on
	MergeSHA         string
	Tag              string
	ReleaseURL       string
	SeenCommentID    int64 // newest issue/PR comment already looked at

	// Plan first: the newest plan comment of Claude's that was handled, and whether
	// Harshit ✅-approved its schema change (needed for a PR that changes migrations).
	PlanCommentID  int64
	SchemaApproved bool
	PlanNotes      string // Harshit's replies to the plan's header message, for the build comment
	PlanHeaderMsg  int64  // that header message's Telegram ID
}

const reqCols = `id, state, created_by, title, spec_version, COALESCE(issue_number,0), issue_url, COALESCE(queued_at,0), created_at, updated_at,
	pr_number, pr_url, head_sha, ci_fix_attempts, stalled, admin_approved_sha, ship_sha, merge_sha, tag, release_url, seen_comment_id,
	plan_comment_id, schema_approved, plan_notes, plan_header_msg`

func scanRequest(r interface{ Scan(...any) error }) (Request, error) {
	var x Request
	var queued, created, updated int64
	err := r.Scan(&x.ID, &x.State, &x.CreatedBy, &x.Title, &x.SpecVersion, &x.IssueNumber, &x.IssueURL, &queued, &created, &updated,
		&x.PRNumber, &x.PRURL, &x.HeadSHA, &x.CIFixAttempts, &x.Stalled, &x.AdminApprovedSHA, &x.ShipSHA, &x.MergeSHA, &x.Tag, &x.ReleaseURL, &x.SeenCommentID,
		&x.PlanCommentID, &x.SchemaApproved, &x.PlanNotes, &x.PlanHeaderMsg)
	if queued != 0 {
		x.QueuedAt = time.UnixMilli(queued)
	}
	x.CreatedAt, x.UpdatedAt = time.UnixMilli(created), time.UnixMilli(updated)
	return x, err
}

func (q *Q) requests(ctx context.Context, where string, args ...any) ([]Request, error) {
	rows, err := q.ex.QueryContext(ctx, `SELECT `+reqCols+` FROM requests WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Request
	for rows.Next() {
		x, err := scanRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (q *Q) RequestByID(ctx context.Context, id int64) (Request, error) {
	return scanRequest(q.ex.QueryRowContext(ctx, `SELECT `+reqCols+` FROM requests WHERE id = ?`, id))
}

// OpenRequestOf is the user's request still being discussed (draft or awaiting the
// ✅ tap), or ok=false.
func (q *Q) OpenRequestOf(ctx context.Context, userID int64) (Request, bool, error) {
	rs, err := q.requests(ctx, `created_by = ? AND state IN ('draft','spec_pending_ok') ORDER BY id DESC LIMIT 1`, userID)
	if err != nil || len(rs) == 0 {
		return Request{}, false, err
	}
	return rs[0], true, nil
}

// ActiveStates are the states in which a request occupies the single build slot (D2):
// planning (Claude writes its plan), awaiting_harshit (Harshit answers it), then the build.
var ActiveStates = []string{"planning", "awaiting_harshit", "building", "demo_sent", "shipping", "releasing"}

// ActiveRequest is the request in the build slot, or ok=false.
func (q *Q) ActiveRequest(ctx context.Context) (Request, bool, error) {
	rs, err := q.requests(ctx, `state IN ('`+strings.Join(ActiveStates, "','")+`') ORDER BY id LIMIT 1`)
	if err != nil || len(rs) == 0 {
		return Request{}, false, err
	}
	return rs[0], true, nil
}

// QueuedRequests is the FIFO backlog, oldest first.
func (q *Q) QueuedRequests(ctx context.Context) ([]Request, error) {
	return q.requests(ctx, `state = 'queued' ORDER BY queued_at, id`)
}

// OpenRequests is every request that isn't finished (for /requests and the agent's context).
func (q *Q) OpenRequests(ctx context.Context) ([]Request, error) {
	return q.requests(ctx, `state NOT IN ('released','cancelled') ORDER BY id`)
}

func (q *Q) InsertRequest(ctx context.Context, createdBy int64, title string) (int64, error) {
	now := q.ms()
	res, err := q.ex.ExecContext(ctx, `INSERT INTO requests(state, created_by, title, created_at, updated_at) VALUES ('draft',?,?,?,?)`,
		createdBy, title, now, now)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// SetRequestState moves a request; closing states set closed_at, queued sets queued_at.
func (q *Q) SetRequestState(ctx context.Context, id int64, state string) error {
	now := q.ms()
	_, err := q.ex.ExecContext(ctx, `UPDATE requests SET state = ?, updated_at = ?,
		queued_at = CASE WHEN ? = 'queued' THEN ? ELSE queued_at END,
		closed_at = CASE WHEN ? IN ('released','cancelled') THEN ? ELSE closed_at END
		WHERE id = ?`, state, now, state, now, state, now, id)
	return err
}

func (q *Q) SetRequestSpec(ctx context.Context, id int64, version int, title string) error {
	_, err := q.ex.ExecContext(ctx, `UPDATE requests SET spec_version = ?, title = ?, updated_at = ? WHERE id = ?`, version, title, q.ms(), id)
	return err
}

func (q *Q) SetRequestIssue(ctx context.Context, id, number int64, url string) error {
	_, err := q.ex.ExecContext(ctx, `UPDATE requests SET issue_number = ?, issue_url = ?, updated_at = ? WHERE id = ?`, number, url, q.ms(), id)
	return err
}

// ---- spec versions ----

type SpecVersion struct {
	RequestID          int64
	Version            int
	Spec               string // JSON (lifecycle.Spec)
	Readback           string
	ReadbackDevanagari string
}

func (q *Q) AddSpecVersion(ctx context.Context, sv SpecVersion) error {
	_, err := q.ex.ExecContext(ctx, `INSERT INTO spec_versions(request_id, version, spec, created_at) VALUES (?,?,?,?)`,
		sv.RequestID, sv.Version, sv.Spec, q.ms())
	return err
}

func (q *Q) SpecVersionOf(ctx context.Context, requestID int64, version int) (SpecVersion, error) {
	sv := SpecVersion{RequestID: requestID, Version: version}
	err := q.ex.QueryRowContext(ctx, `SELECT spec, readback, readback_devanagari FROM spec_versions WHERE request_id = ? AND version = ?`,
		requestID, version).Scan(&sv.Spec, &sv.Readback, &sv.ReadbackDevanagari)
	return sv, err
}

func (q *Q) SetReadback(ctx context.Context, requestID int64, version int, readback, devanagari string) error {
	_, err := q.ex.ExecContext(ctx, `UPDATE spec_versions SET readback = ?, readback_devanagari = ? WHERE request_id = ? AND version = ?`,
		readback, devanagari, requestID, version)
	return err
}

// ---- confirmations (button tokens) ----

type Confirmation struct {
	Token       string
	RequestID   int64
	Kind        string
	BoundTo     string
	TgChatID    int64
	TgMessageID int64
	ExpiresAt   time.Time
	Used        bool
}

func (q *Q) AddConfirmation(ctx context.Context, c Confirmation) error {
	_, err := q.ex.ExecContext(ctx, `INSERT INTO confirmations(token, request_id, kind, bound_to, expires_at) VALUES (?,?,?,?,?)`,
		c.Token, c.RequestID, c.Kind, c.BoundTo, c.ExpiresAt.UnixMilli())
	return err
}

// ErrNoConfirmation: the token doesn't exist (forged or from another bot).
var ErrNoConfirmation = errors.New("unknown confirmation token")

func (q *Q) ConfirmationByToken(ctx context.Context, token string) (Confirmation, error) {
	var c Confirmation
	var exp int64
	var used sql.NullInt64
	err := q.ex.QueryRowContext(ctx, `SELECT token, request_id, kind, bound_to, tg_chat_id, tg_message_id, expires_at, used_at
		FROM confirmations WHERE token = ?`, token).Scan(&c.Token, &c.RequestID, &c.Kind, &c.BoundTo, &c.TgChatID, &c.TgMessageID, &exp, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNoConfirmation
	}
	c.ExpiresAt, c.Used = time.UnixMilli(exp), used.Valid
	return c, err
}

// UseConfirmations marks every still-open token of a request as used (by userID, 0 =
// invalidated by the system), so no button of an old read-back works any more.
// With kinds, only tokens of those kinds are marked.
func (q *Q) UseConfirmations(ctx context.Context, requestID, userID int64, kinds ...string) error {
	var by any
	if userID != 0 {
		by = userID
	}
	query := `UPDATE confirmations SET used_at = ?, used_by = ? WHERE request_id = ? AND used_at IS NULL`
	args := []any{q.ms(), by, requestID}
	if len(kinds) > 0 {
		query += ` AND kind IN (` + strings.TrimSuffix(strings.Repeat("?,", len(kinds)), ",") + `)`
		for _, k := range kinds {
			args = append(args, k)
		}
	}
	_, err := q.ex.ExecContext(ctx, query, args...)
	return err
}

// SetConfirmationMessage records where the buttons were sent (to clear them later).
func (q *Q) SetConfirmationMessage(ctx context.Context, tokens []string, chatID, messageID int64) error {
	for _, t := range tokens {
		if _, err := q.ex.ExecContext(ctx, `UPDATE confirmations SET tg_chat_id = ?, tg_message_id = ? WHERE token = ?`, chatID, messageID, t); err != nil {
			return err
		}
	}
	return nil
}

// ButtonMessagesOf lists the distinct messages carrying a request's buttons that are
// still open (to clear them when the request moves on).
func (q *Q) ButtonMessagesOf(ctx context.Context, requestID int64) ([][2]int64, error) {
	rows, err := q.ex.QueryContext(ctx, `SELECT DISTINCT tg_chat_id, tg_message_id FROM confirmations
		WHERE request_id = ? AND used_at IS NULL AND tg_message_id <> 0`, requestID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out [][2]int64
	for rows.Next() {
		var c [2]int64
		if err := rows.Scan(&c[0], &c[1]); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// AddRequestEvent writes an audit row for a transition.
func (q *Q) AddRequestEvent(ctx context.Context, requestID int64, actor, kind, from, to, detailJSON string) error {
	if detailJSON == "" {
		detailJSON = "{}"
	}
	_, err := q.ex.ExecContext(ctx, `INSERT INTO events(request_id, actor, kind, from_state, to_state, detail, at) VALUES (?,?,?,?,?,?,?)`,
		requestID, actor, kind, nullIfEmpty(from), nullIfEmpty(to), detailJSON, q.ms())
	return err
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// buildCols are the M6 columns SetRequestBuild may write.
var buildCols = map[string]bool{"pr_number": true, "pr_url": true, "head_sha": true, "ci_fix_attempts": true, "stalled": true,
	"admin_approved_sha": true, "ship_sha": true, "merge_sha": true, "tag": true, "release_url": true, "seen_comment_id": true,
	"plan_comment_id": true, "schema_approved": true, "plan_notes": true, "plan_header_msg": true}

// SetRequestBuild writes M6 build fields, e.g. {"head_sha": sha, "ci_fix_attempts": 0}.
func (q *Q) SetRequestBuild(ctx context.Context, id int64, fields map[string]any) error {
	if len(fields) == 0 {
		return nil
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		if !buildCols[k] {
			return fmt.Errorf("SetRequestBuild: unknown column %q", k)
		}
		keys = append(keys, k)
	}
	sort.Strings(keys) // stable SQL
	sets := make([]string, 0, len(keys)+1)
	args := make([]any, 0, len(keys)+2)
	for _, k := range keys {
		sets = append(sets, k+" = ?")
		args = append(args, fields[k])
	}
	sets = append(sets, "updated_at = ?")
	args = append(args, q.ms(), id)
	_, err := q.ex.ExecContext(ctx, `UPDATE requests SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
	return err
}

// AddDemo records that a head was shown to the client; false if it already was.
func (q *Q) AddDemo(ctx context.Context, requestID int64, sha string, runID int64) (bool, error) {
	res, err := q.ex.ExecContext(ctx, `INSERT INTO demos(request_id, head_sha, run_id, sent_at) VALUES (?,?,?,?)
		ON CONFLICT(request_id, head_sha) DO NOTHING`, requestID, sha, runID, q.ms())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// HasDemo reports whether a head was already shown.
func (q *Q) HasDemo(ctx context.Context, requestID int64, sha string) (bool, error) {
	var n int
	err := q.ex.QueryRowContext(ctx, `SELECT COUNT(*) FROM demos WHERE request_id = ? AND head_sha = ?`, requestID, sha).Scan(&n)
	return n > 0, err
}
