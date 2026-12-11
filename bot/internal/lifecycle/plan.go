package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/thegamer1907/gopal-v2/bot/internal/store"
)

// Plan first (2026-12-10, after prod request #2 shipped a schema change and three
// interpretation calls Claude made on its own): Claude's first run on an issue only
// writes a plan. A plan with a schema change or questions waits for Harshit's answers on
// Telegram (awaiting_harshit); then the bot tells Claude to build, with the answers.
//
//	planning ──plan, nothing to decide──► building
//	planning ──plan with items──► awaiting_harshit ──last answer──► building
//	building ──new plan (Claude hit a new question while building)──► awaiting_harshit

// PlanMarker starts the comment that carries Claude's plan (.github/workflows/claude.yml).
const PlanMarker = "<!-- gopal-bot:plan -->"

// SchemaHoldReason is the stall reason while a PR changing migrations waits for /approve.
const SchemaHoldReason = "the PR changes the database without your approval: /approve it"

// Limits on a plan, so it fits Telegram buttons and stays answerable.
const (
	MaxPlanQuestions   = 8
	MaxPlanOptions     = 5
	MaxPlanAssumptions = 12
)

type SchemaChange struct {
	Needed       bool   `json:"needed"`
	MigrationSQL string `json:"migration_sql"`
	Why          string `json:"why"`
}

type PlanQuestion struct {
	Question    string   `json:"question"`
	Options     []string `json:"options"`
	Recommended *int     `json:"recommended"` // index into Options; null = no recommendation
}

// Plan is what Claude posts before building. Assumptions are the calls Claude made
// itself (tuning, 2026-12-11: questions are only for what Harshit might decide
// differently and would be costly to change later); Harshit sees them but they don't
// block the build.
type Plan struct {
	Summary     string         `json:"summary"`
	Schema      SchemaChange   `json:"schema_change"`
	Questions   []PlanQuestion `json:"questions"`
	Assumptions []string       `json:"assumptions"`
}

// Items is how many things Harshit must answer.
func (p Plan) Items() int {
	n := len(p.Questions)
	if p.Schema.Needed {
		n++
	}
	return n
}

var planJSONRe = regexp.MustCompile("(?s)```(?:json)?\\s*(\\{.*\\})\\s*```")

// ParsePlan reads a plan comment. ok=false: not a plan comment (no marker). An error
// means it is one but can't be used; the reason is sent back to Claude.
func ParsePlan(body string) (p Plan, ok bool, err error) {
	i := strings.Index(body, PlanMarker)
	if i < 0 {
		return p, false, nil
	}
	m := planJSONRe.FindStringSubmatch(body[i+len(PlanMarker):])
	if m == nil {
		return p, true, errors.New("no ```json block after the plan marker")
	}
	dec := json.NewDecoder(strings.NewReader(m[1]))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return p, true, fmt.Errorf("the JSON doesn't match the format: %v", err)
	}
	p.Summary = strings.TrimSpace(p.Summary)
	p.Schema.MigrationSQL = strings.TrimSpace(p.Schema.MigrationSQL)
	p.Schema.Why = strings.TrimSpace(p.Schema.Why)
	var problems []string
	if p.Summary == "" {
		problems = append(problems, "summary is empty")
	}
	if p.Schema.Needed && p.Schema.MigrationSQL == "" {
		problems = append(problems, "schema_change.needed is true but migration_sql is empty")
	}
	if !p.Schema.Needed && p.Schema.MigrationSQL != "" {
		problems = append(problems, "schema_change has migration_sql but needed is false")
	}
	if len(p.Assumptions) > MaxPlanAssumptions {
		problems = append(problems, fmt.Sprintf("%d assumptions; at most %d", len(p.Assumptions), MaxPlanAssumptions))
	}
	for i := range p.Assumptions {
		if p.Assumptions[i] = strings.TrimSpace(p.Assumptions[i]); p.Assumptions[i] == "" {
			problems = append(problems, fmt.Sprintf("assumption %d is empty", i+1))
		}
	}
	if len(p.Questions) > MaxPlanQuestions {
		problems = append(problems, fmt.Sprintf("%d questions; at most %d", len(p.Questions), MaxPlanQuestions))
	}
	for qi := range p.Questions {
		q := &p.Questions[qi]
		q.Question = strings.TrimSpace(q.Question)
		if q.Question == "" {
			problems = append(problems, fmt.Sprintf("question %d is empty", qi+1))
		}
		if len(q.Options) < 2 || len(q.Options) > MaxPlanOptions {
			problems = append(problems, fmt.Sprintf("question %d has %d options; give 2 to %d", qi+1, len(q.Options), MaxPlanOptions))
		}
		for oi, o := range q.Options {
			if q.Options[oi] = strings.TrimSpace(o); q.Options[oi] == "" {
				problems = append(problems, fmt.Sprintf("question %d option %d is empty", qi+1, oi+1))
			}
		}
		if q.Recommended != nil && (*q.Recommended < 0 || *q.Recommended >= len(q.Options)) {
			problems = append(problems, fmt.Sprintf("question %d: recommended is not an option index (0-based)", qi+1))
		}
	}
	if len(problems) > 0 {
		return p, true, errors.New(strings.Join(problems, "; "))
	}
	return p, true, nil
}

// PlanPrompt is one item to ask Harshit, with its button tokens: one per option for a
// question, one (✅ approve) for the schema change.
type PlanPrompt struct {
	Item   store.PlanItem
	Tokens []string
}

// PlanOutcome is what PlanReceived did. Build: tell Claude to build now (nothing to
// decide). Otherwise Prompts are the items to send Harshit.
type PlanOutcome struct {
	Request store.Request
	From    string
	Build   bool
	Prompts []PlanPrompt
}

// PlanReceived handles a plan comment (T22/T23, or T26 during a build).
func (e Engine) PlanReceived(ctx context.Context, q *store.Q, id, commentID int64, p Plan) (PlanOutcome, error) {
	req, err := e.active(ctx, q, id)
	out := PlanOutcome{Request: req, From: req.State}
	if err != nil {
		return out, err
	}
	if req.State != "planning" && req.State != "building" {
		return out, reject("request #%d is %s; a plan only counts while planning or building", id, req.State)
	}
	if commentID <= req.PlanCommentID {
		return out, reject("plan comment %d was already handled", commentID)
	}
	fields := map[string]any{"plan_comment_id": commentID, "stalled": "", "plan_notes": "", "plan_header_msg": 0}
	to := req.State
	if p.Items() == 0 {
		out.Build = req.State == "planning"
		to = "building"
	} else {
		to = "awaiting_harshit"
		if p.Schema.Needed {
			fields["schema_approved"] = false // a new schema change needs its own ✅
		}
	}
	if err := q.SetRequestBuild(ctx, id, fields); err != nil {
		return out, err
	}
	n := 0
	add := func(it store.PlanItem, bounds ...string) error {
		n++
		it.RequestID, it.PlanCommentID, it.N = id, commentID, n
		itemID, err := q.AddPlanItem(ctx, it)
		if err != nil {
			return err
		}
		pp := PlanPrompt{}
		for _, b := range bounds {
			tok := newToken()
			if err := q.AddConfirmation(ctx, store.Confirmation{Token: tok, RequestID: id, Kind: "plan_answer",
				BoundTo: fmt.Sprintf("item:%d:%s", itemID, b), ExpiresAt: e.now().Add(TokenTTL)}); err != nil {
				return err
			}
			pp.Tokens = append(pp.Tokens, tok)
		}
		if pp.Item, err = q.PlanItemByID(ctx, itemID); err != nil {
			return err
		}
		out.Prompts = append(out.Prompts, pp)
		return nil
	}
	if p.Schema.Needed {
		text := p.Schema.MigrationSQL
		if p.Schema.Why != "" {
			text = p.Schema.Why + "\n\n" + text
		}
		if err := add(store.PlanItem{Kind: "schema", Text: text, Recommended: -1}, "approve"); err != nil {
			return out, err
		}
	}
	for _, pq := range p.Questions {
		rec := -1
		if pq.Recommended != nil {
			rec = *pq.Recommended
		}
		bounds := make([]string, len(pq.Options))
		for i := range bounds {
			bounds[i] = strconv.Itoa(i)
		}
		if err := add(store.PlanItem{Kind: "question", Text: pq.Question, Options: pq.Options, Recommended: rec}, bounds...); err != nil {
			return out, err
		}
	}
	if to != req.State {
		if err := q.SetRequestState(ctx, id, to); err != nil {
			return out, err
		}
	}
	if err := q.AddRequestEvent(ctx, id, "github", "plan", req.State, to,
		fmt.Sprintf(`{"comment":%d,"items":%d,"schema":%v}`, commentID, p.Items(), p.Schema.Needed)); err != nil {
		return out, err
	}
	out.Request, err = q.RequestByID(ctx, id)
	return out, err
}

// PlanAnswer is what AnswerPlan did. Done: every item of the plan is answered and the
// request is building again; Items are all of them, for the build comment.
type PlanAnswer struct {
	Request store.Request
	Item    store.PlanItem
	Items   []store.PlanItem
	Done    bool
}

// AnswerPlan records Harshit's answer to a plan item (T24/T25): a tapped option, ✅ on
// the schema change (approved), or Harshit's own words in a reply. A later answer to the same
// item replaces the earlier one while others are still open.
func (e Engine) AnswerPlan(ctx context.Context, q *store.Q, itemID int64, answer string, approved bool, actor string) (PlanAnswer, error) {
	var out PlanAnswer
	item, err := q.PlanItemByID(ctx, itemID)
	if err != nil {
		return out, reject("no plan item %d", itemID)
	}
	req, err := q.RequestByID(ctx, item.RequestID)
	if err != nil {
		return out, err
	}
	out.Request, out.Item = req, item
	if req.State != "awaiting_harshit" || item.PlanCommentID != req.PlanCommentID {
		return out, reject("request #%d is %s; that question is closed", req.ID, req.State)
	}
	if answer = strings.TrimSpace(answer); answer == "" {
		return out, reject("empty answer")
	}
	if err := q.AnswerPlanItem(ctx, itemID, answer, approved && item.Kind == "schema"); err != nil {
		return out, err
	}
	if err := q.UseConfirmationsBound(ctx, req.ID, 0, "plan_answer", fmt.Sprintf("item:%d:", itemID)); err != nil {
		return out, err
	}
	if out.Items, err = q.PlanItemsOf(ctx, req.ID, req.PlanCommentID); err != nil {
		return out, err
	}
	out.Done = true
	schemaOK := req.SchemaApproved
	for _, it := range out.Items {
		if !it.Answered() {
			out.Done = false
		}
		if it.Kind == "schema" {
			schemaOK = it.Approved
		}
	}
	to := req.State
	if out.Done {
		to = "building"
		if err := q.SetRequestBuild(ctx, req.ID, map[string]any{"schema_approved": schemaOK}); err != nil {
			return out, err
		}
		if err := q.SetRequestState(ctx, req.ID, to); err != nil {
			return out, err
		}
	}
	if err := q.AddRequestEvent(ctx, req.ID, actor, "plan_answer", req.State, to,
		fmt.Sprintf(`{"item":%d,"n":%d,"approved":%v,"done":%v}`, itemID, item.N, approved, out.Done)); err != nil {
		return out, err
	}
	if out.Item, err = q.PlanItemByID(ctx, itemID); err != nil {
		return out, err
	}
	out.Request, err = q.RequestByID(ctx, req.ID)
	return out, err
}

// planTap is a tap on a plan item's button (only Harshit may answer).
func (e Engine) planTap(ctx context.Context, q *store.Q, c store.Confirmation, res TapResult, role, actor string) (TapResult, error) {
	if role != "admin" {
		return res, ErrNotAllowed
	}
	rest, ok := strings.CutPrefix(c.BoundTo, "item:")
	idStr, opt, ok2 := strings.Cut(rest, ":")
	itemID, err := strconv.ParseInt(idStr, 10, 64)
	if !ok || !ok2 || err != nil {
		return res, ErrStaleButton
	}
	item, err := q.PlanItemByID(ctx, itemID)
	if err != nil {
		return res, ErrStaleButton
	}
	answer, approved := "", false
	if opt == "approve" {
		answer, approved = "Approved as proposed", true
	} else {
		i, err := strconv.Atoi(opt)
		if err != nil || i < 0 || i >= len(item.Options) {
			return res, ErrStaleButton
		}
		answer = item.Options[i]
	}
	pa, err := e.AnswerPlan(ctx, q, itemID, answer, approved, actor)
	var rej *Rejection
	if errors.As(err, &rej) {
		return res, ErrStaleButton
	}
	if err != nil {
		return res, err
	}
	res.Request, res.Plan = pa.Request, &pa
	return res, nil
}

// AddPlanNote keeps Harshit's reply to the plan's header message (e.g. overriding one of
// Claude's assumptions) for the build comment. Only while his answers are still open.
func (e Engine) AddPlanNote(ctx context.Context, q *store.Q, id int64, note, actor string) (store.Request, error) {
	req, err := q.RequestByID(ctx, id)
	if err != nil {
		return req, reject("no request #%d", id)
	}
	if req.State != "awaiting_harshit" {
		return req, reject("request #%d is %s; the plan is closed", id, req.State)
	}
	if note = strings.TrimSpace(note); note == "" {
		return req, reject("empty note")
	}
	notes := note
	if req.PlanNotes != "" {
		notes = req.PlanNotes + "\n" + note
	}
	if err := q.SetRequestBuild(ctx, id, map[string]any{"plan_notes": notes}); err != nil {
		return req, err
	}
	if err := q.AddRequestEvent(ctx, id, actor, "plan_note", req.State, req.State, ""); err != nil {
		return req, err
	}
	return q.RequestByID(ctx, id)
}
