package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// ---- plan items (plan first: lifecycle.PlanReceived / AnswerPlan) ----

// PlanItem is one thing Harshit decides before Claude builds: the plan's schema change
// (kind "schema", approved with ✅) or one of Claude's questions (kind "question").
type PlanItem struct {
	ID            int64
	RequestID     int64
	PlanCommentID int64
	N             int // order in the plan, from 1
	Kind          string
	Text          string
	Options       []string
	Recommended   int // index into Options, -1 = none
	TgChatID      int64
	TgMessageID   int64 // the Telegram message asking it (a reply to it is the answer)
	Answer        string
	Approved      bool // schema item: ✅ tapped (a typed reply is an instruction, not an approval)
	AnsweredAt    time.Time
}

func (p PlanItem) Answered() bool { return !p.AnsweredAt.IsZero() }

const planCols = `id, request_id, plan_comment_id, n, kind, text, options, recommended, tg_chat_id, tg_message_id, answer, approved, answered_at`

func scanPlanItem(r interface{ Scan(...any) error }) (PlanItem, error) {
	var p PlanItem
	var opts string
	var answered sql.NullInt64
	err := r.Scan(&p.ID, &p.RequestID, &p.PlanCommentID, &p.N, &p.Kind, &p.Text, &opts, &p.Recommended, &p.TgChatID, &p.TgMessageID,
		&p.Answer, &p.Approved, &answered)
	if err != nil {
		return p, err
	}
	if answered.Valid {
		p.AnsweredAt = time.UnixMilli(answered.Int64)
	}
	return p, json.Unmarshal([]byte(opts), &p.Options)
}

func (q *Q) AddPlanItem(ctx context.Context, p PlanItem) (int64, error) {
	if p.Options == nil {
		p.Options = []string{}
	}
	opts, _ := json.Marshal(p.Options)
	res, err := q.ex.ExecContext(ctx, `INSERT INTO plan_items(request_id, plan_comment_id, n, kind, text, options, recommended) VALUES (?,?,?,?,?,?,?)`,
		p.RequestID, p.PlanCommentID, p.N, p.Kind, p.Text, string(opts), p.Recommended)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (q *Q) PlanItemByID(ctx context.Context, id int64) (PlanItem, error) {
	return scanPlanItem(q.ex.QueryRowContext(ctx, `SELECT `+planCols+` FROM plan_items WHERE id = ?`, id))
}

// ErrNoPlanItem: the message isn't one of the plan questions.
var ErrNoPlanItem = errors.New("no plan item")

// PlanItemByMessage finds the plan item a Telegram message asked (for a reply to it).
func (q *Q) PlanItemByMessage(ctx context.Context, chatID, messageID int64) (PlanItem, error) {
	p, err := scanPlanItem(q.ex.QueryRowContext(ctx, `SELECT `+planCols+` FROM plan_items WHERE tg_chat_id = ? AND tg_message_id = ?`,
		chatID, messageID))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNoPlanItem
	}
	return p, err
}

// PlanItemsOf lists one plan's items in order.
func (q *Q) PlanItemsOf(ctx context.Context, requestID, planCommentID int64) ([]PlanItem, error) {
	rows, err := q.ex.QueryContext(ctx, `SELECT `+planCols+` FROM plan_items WHERE request_id = ? AND plan_comment_id = ? ORDER BY n`,
		requestID, planCommentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PlanItem
	for rows.Next() {
		p, err := scanPlanItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// AnswerPlanItem records (or replaces) an item's answer.
func (q *Q) AnswerPlanItem(ctx context.Context, id int64, answer string, approved bool) error {
	_, err := q.ex.ExecContext(ctx, `UPDATE plan_items SET answer = ?, approved = ?, answered_at = ? WHERE id = ?`, answer, approved, q.ms(), id)
	return err
}

// SetPlanItemMessage records the Telegram message that asked the item.
func (q *Q) SetPlanItemMessage(ctx context.Context, id, chatID, messageID int64) error {
	_, err := q.ex.ExecContext(ctx, `UPDATE plan_items SET tg_chat_id = ?, tg_message_id = ? WHERE id = ?`, chatID, messageID, id)
	return err
}

// UseConfirmationsBound marks a request's open tokens of one kind bound to exactly
// boundTo, or (prefix) to anything starting with it, as used.
func (q *Q) UseConfirmationsBound(ctx context.Context, requestID, userID int64, kind, boundPrefix string) error {
	var by any
	if userID != 0 {
		by = userID
	}
	_, err := q.ex.ExecContext(ctx, `UPDATE confirmations SET used_at = ?, used_by = ?
		WHERE request_id = ? AND used_at IS NULL AND kind = ? AND substr(bound_to, 1, ?) = ?`,
		q.ms(), by, requestID, kind, len(boundPrefix), boundPrefix)
	return err
}

// RequestByPlanHeader finds the request whose plan header is that Telegram message.
func (q *Q) RequestByPlanHeader(ctx context.Context, messageID int64) (Request, bool, error) {
	rs, err := q.requests(ctx, `plan_header_msg = ? AND plan_header_msg <> 0 ORDER BY id DESC LIMIT 1`, messageID)
	if err != nil || len(rs) == 0 {
		return Request{}, false, err
	}
	return rs[0], true, nil
}
