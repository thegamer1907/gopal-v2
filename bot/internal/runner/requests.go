package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/thegamer1907/gopal-v2/bot/internal/lifecycle"
	"github.com/thegamer1907/gopal-v2/bot/internal/store"
	"github.com/thegamer1907/gopal-v2/bot/internal/telegram"
)

// requestSession implements agent.RequestTools for one agent turn. Each tool call runs
// its lifecycle transition in its own transaction right away; the messages it causes
// (the read-back with buttons, the admin's "request started" note) are collected and
// queued with the turn's reply, so they arrive in order after it. A retried turn is
// harmless: an unchanged draft makes no new version, and a repeated proposal just
// re-issues the buttons (the old ones stop working).
type requestSession struct {
	r    *Runner
	job  AgentJob
	mode string // text | voice

	proposal *proposal
	cancel   *cancelAsk
	started  []store.Request // requests created this turn (the admin is told)
	changes  []changeAsk     // request_changes calls: sent to Claude with the reply
}

type changeAsk struct {
	req    store.Request
	body   string // the PR comment
	quotes []string
}

type proposal struct {
	req        store.Request
	buttons    lifecycle.Buttons
	readback   string
	devanagari string
}

type cancelAsk struct {
	req     store.Request
	buttons lifecycle.Buttons
}

func (s *requestSession) RunRequestTool(ctx context.Context, name string, input []byte) (string, bool) {
	var (
		out string
		err error
	)
	switch name {
	case "draft_spec":
		out, err = s.draft(ctx, input)
	case "remove_change":
		out, err = s.removeChange(ctx, input)
	case "propose_spec_for_confirmation":
		out, err = s.propose(ctx, input)
	case "cancel_request":
		out, err = s.askCancel(ctx, input)
	case "request_changes":
		out, err = s.requestChanges(ctx, input)
	default:
		return "unknown tool " + name, true
	}
	if err != nil {
		var rej *lifecycle.Rejection
		if errors.As(err, &rej) {
			return "Not done: " + rej.Reason, true
		}
		s.r.Log.Error("request tool failed", "tool", name, "err", err)
		return "Internal error; tell the user something went wrong and Harshit will look at it.", true
	}
	return out, false
}

func (s *requestSession) draft(ctx context.Context, input []byte) (string, error) {
	var in struct {
		Number int `json:"change_number"`
		lifecycle.Change
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", &lifecycle.Rejection{Reason: "invalid input: " + err.Error()}
	}
	var (
		req     store.Request
		created bool
	)
	err := s.r.Store.Tx(ctx, func(q *store.Q) error {
		var err error
		req, created, err = s.r.Lifecycle.Draft(ctx, q, s.job.UserID, "agent:"+s.job.Role, in.Number, in.Change)
		return err
	})
	if err != nil {
		return "", err
	}
	if created {
		s.started = append(s.started, req)
	}
	s.proposal = nil // a proposal made earlier in this turn is outdated now
	return s.specStatus(ctx, req), nil
}

func (s *requestSession) removeChange(ctx context.Context, input []byte) (string, error) {
	var in struct {
		Number int `json:"change_number"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", &lifecycle.Rejection{Reason: "invalid input: " + err.Error()}
	}
	var req store.Request
	err := s.r.Store.Tx(ctx, func(q *store.Q) error {
		var err error
		req, err = s.r.Lifecycle.RemoveChange(ctx, q, s.job.UserID, "agent:"+s.job.Role, in.Number)
		return err
	})
	if err != nil {
		return "", err
	}
	s.proposal = nil
	return fmt.Sprintf("Removed change %d. ", in.Number) + s.specStatus(ctx, req), nil
}

// specStatus tells the model where the request stands after a draft change: its
// numbered changes and what's still missing before it can be proposed.
func (s *requestSession) specStatus(ctx context.Context, req store.Request) string {
	sv, _ := s.r.Store.Q().SpecVersionOf(ctx, req.ID, req.SpecVersion)
	parsed, _ := lifecycle.ParseSpec(sv.Spec)
	var titles []string
	for i, c := range parsed.Changes {
		titles = append(titles, fmt.Sprintf("%d. %s", i+1, c.Title))
	}
	msg := fmt.Sprintf("Saved request #%d, spec v%d (state %s), %d of at most %d changes: %s.",
		req.ID, req.SpecVersion, req.State, len(parsed.Changes), lifecycle.MaxChanges, strings.Join(titles, "; "))
	if miss := parsed.Missing(); len(miss) > 0 {
		msg += " Still missing before it can be proposed: " + strings.Join(miss, ", ") + "."
	} else {
		msg += " Complete: propose it (reading back all the changes) when there are no open questions."
	}
	return msg
}

func (s *requestSession) propose(ctx context.Context, input []byte) (string, error) {
	var in struct {
		Readback   string `json:"readback"`
		Devanagari string `json:"readback_devanagari"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", &lifecycle.Rejection{Reason: "invalid input: " + err.Error()}
	}
	if s.mode == "voice" && s.job.Role == "client" && strings.TrimSpace(in.Devanagari) == "" {
		return "", &lifecycle.Rejection{Reason: "reply mode is voice: readback_devanagari is required"}
	}
	var (
		req  store.Request
		btns lifecycle.Buttons
	)
	err := s.r.Store.Tx(ctx, func(q *store.Q) error {
		var err error
		req, btns, err = s.r.Lifecycle.Propose(ctx, q, s.job.UserID, "agent:"+s.job.Role, in.Readback, in.Devanagari)
		return err
	})
	if err != nil {
		return "", err
	}
	s.proposal = &proposal{req: req, buttons: btns, readback: strings.TrimSpace(in.Readback), devanagari: strings.TrimSpace(in.Devanagari)}
	more := " and ➕ (add another change)"
	if _, ok := btns["spec_more"]; !ok {
		more = "; it's full, so there's no ➕ button"
	}
	return fmt.Sprintf("Request #%d v%d will be read back after your reply line, with ✅ (build it now)%s. Nothing is built until the ✅ tap.", req.ID, req.SpecVersion, more), nil
}

func (s *requestSession) askCancel(ctx context.Context, input []byte) (string, error) {
	var in struct {
		RequestID int64 `json:"request_id"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", &lifecycle.Rejection{Reason: "invalid input: " + err.Error()}
	}
	var (
		req  store.Request
		btns lifecycle.Buttons
	)
	err := s.r.Store.Tx(ctx, func(q *store.Q) error {
		var err error
		req, btns, err = s.r.Lifecycle.AskCancel(ctx, q, in.RequestID)
		return err
	})
	if err != nil {
		return "", err
	}
	s.cancel = &cancelAsk{req: req, buttons: btns}
	return fmt.Sprintf("Yes/No buttons to cancel request #%d will be sent after your reply.", req.ID), nil
}

func (s *requestSession) requestChanges(ctx context.Context, input []byte) (string, error) {
	var in struct {
		RequestID   int64    `json:"request_id"`
		Instruction string   `json:"instruction_en"`
		Quotes      []string `json:"client_quotes"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return "", &lifecycle.Rejection{Reason: "invalid input: " + err.Error()}
	}
	in.Instruction = strings.TrimSpace(in.Instruction)
	if in.Instruction == "" {
		return "", &lifecycle.Rejection{Reason: "instruction_en is required"}
	}
	var req store.Request
	err := s.r.Store.Tx(ctx, func(q *store.Q) error {
		var err error
		req, err = s.r.Lifecycle.RequestChanges(ctx, q, in.RequestID, "agent:"+s.job.Role)
		return err
	})
	if err != nil {
		return "", err
	}
	// Starts with "@claude": the only kind of bot comment claude.yml acts on.
	body := "@claude " + in.Instruction
	if len(in.Quotes) > 0 {
		who := "The client's"
		if s.job.Role == "admin" {
			who = "Harshit's"
		}
		body += "\n\n" + who + " words (as received; voice notes are speech-to-text):\n> " + strings.Join(in.Quotes, "\n>\n> ")
	}
	body += "\n\nUpdate this PR (same branch), keep the regression tests, update the demo block if the screens change, and refresh the For the client summary."
	s.changes = append(s.changes, changeAsk{req: req, body: body, quotes: in.Quotes})
	return fmt.Sprintf("Sent to Claude on PR #%d. A new demo will follow when it's ready.", req.PRNumber), nil
}

// ---- messages with buttons ----

// SendButtonsJob ("tg.send_buttons"): a message with an inline keyboard. Tokens are the
// confirmation tokens on it, so we can record which message carries them.
type SendButtonsJob struct {
	ChatID int64               `json:"chat_id"`
	UserID int64               `json:"user_id"`
	Text   string              `json:"text"`
	Rows   [][]telegram.Button `json:"rows"`
	Tokens []string            `json:"tokens"`
	// PlanItemID: the message asks this plan item (a reply to it answers it).
	PlanItemID int64 `json:"plan_item_id,omitempty"`
}

const tapPrefix = "t:" // callback_data = "t:" + token

// readbackRows: [✅ build now] [➕ add more] / [✏️ change] [❌ drop]. ➕ is left out once
// the request holds lifecycle.MaxChanges changes (Propose issues no spec_more token).
func readbackRows(role string, b lifecycle.Buttons) [][]telegram.Button {
	ok, more, change, drop := "✅ Bas, ab banao", "➕ Aur kuch hai", "✏️ Badlav", "❌ Rehne do"
	if role == "admin" {
		ok, more, change, drop = "✅ Build it now", "➕ Add more", "✏️ Change", "❌ Drop"
	}
	first := []telegram.Button{{Text: ok, Data: tapPrefix + b["spec_ok"]}}
	if t, has := b["spec_more"]; has {
		first = append(first, telegram.Button{Text: more, Data: tapPrefix + t})
	}
	return [][]telegram.Button{
		first,
		{{Text: change, Data: tapPrefix + b["spec_change"]}, {Text: drop, Data: tapPrefix + b["cancel_ok"]}},
	}
}

func cancelRows(role string, b lifecycle.Buttons) [][]telegram.Button {
	yes, no := "Haan, band karo", "Nahi"
	if role == "admin" {
		yes, no = "Yes, cancel it", "No"
	}
	return [][]telegram.Button{{{Text: yes, Data: tapPrefix + b["cancel_ok"]}, {Text: no, Data: tapPrefix + b["cancel_no"]}}}
}

func tokensOf(b lifecycle.Buttons) []string {
	var out []string
	for _, k := range []string{"spec_ok", "spec_more", "spec_change", "cancel_ok", "cancel_no"} {
		if t, ok := b[k]; ok {
			out = append(out, t)
		}
	}
	return out
}

func (r *Runner) sendButtons(ctx context.Context, it store.OutboxItem) outcome {
	var p SendButtonsJob
	if err := json.Unmarshal(it.Payload, &p); err != nil {
		return outcome{err: fmt.Errorf("decode payload: %w", err), permanent: true}
	}
	msgID, err := r.Sender.SendButtons(ctx, p.ChatID, p.Text, p.Rows)
	if err != nil {
		return outcome{err: err, permanent: !r.Retryable(err)}
	}
	return outcome{
		result: []byte(mustJSON(map[string]int64{"message_id": msgID})),
		onDone: func(q *store.Q) error {
			if _, err := q.AddMessage(ctx, store.Message{UserID: p.UserID, Direction: "out", TgChatID: p.ChatID, TgMessageID: msgID,
				Kind: "buttons", Text: p.Text}); err != nil {
				return err
			}
			if p.PlanItemID != 0 {
				if err := q.SetPlanItemMessage(ctx, p.PlanItemID, p.ChatID, msgID); err != nil {
					return err
				}
			}
			return q.SetConfirmationMessage(ctx, p.Tokens, p.ChatID, msgID)
		},
	}
}

// ---- context for the agent ----

var stateWords = map[string]string{
	"draft": "draft (being discussed)", "spec_pending_ok": "waiting for the ✅ tap on the read-back",
	"queued": "queued (starts after the current one)", "planning": "Claude is planning it (before building)",
	"awaiting_harshit": "waiting for Harshit to answer Claude's questions before building", "building": "being built", "demo_sent": "demo sent (waiting for 🚀 or changes)",
	"shipping": "shipping (being merged)", "releasing": "releasing (new version being built)",
}

// requestsContext describes the open requests for the system prompt, with the full
// spec of the user's own request under discussion.
func (r *Runner) requestsContext(ctx context.Context, userID int64) string {
	q := r.Store.Q()
	reqs, err := q.OpenRequests(ctx)
	if err != nil {
		r.Log.Error("load requests", "err", err)
		return ""
	}
	if len(reqs) == 0 {
		return "No open requests."
	}
	var b strings.Builder
	for _, x := range reqs {
		who := "the client's"
		if u, err := q.UserByID(ctx, x.CreatedBy); err == nil && u.Role == "admin" {
			who = "Harshit's"
		}
		fmt.Fprintf(&b, "- #%d %q (%s): %s\n", x.ID, x.Title, who, stateWords[x.State])
		if x.CreatedBy == userID && (x.State == "draft" || x.State == "spec_pending_ok") {
			if sv, err := q.SpecVersionOf(ctx, x.ID, x.SpecVersion); err == nil {
				if spec, err := lifecycle.ParseSpec(sv.Spec); err == nil {
					fmt.Fprintf(&b, "  This user's open request, spec v%d, %d of at most %d changes:\n", x.SpecVersion, len(spec.Changes), lifecycle.MaxChanges)
					for i, c := range spec.Changes {
						js, _ := json.Marshal(c)
						fmt.Fprintf(&b, "  - change %d: %s\n", i+1, js)
					}
				}
			}
		}
	}
	return strings.TrimSpace(b.String())
}
