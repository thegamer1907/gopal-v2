package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/thegamer1907/gopal-v2/bot/internal/lifecycle"
	"github.com/thegamer1907/gopal-v2/bot/internal/store"
	"github.com/thegamer1907/gopal-v2/bot/internal/telegram"
)

// AnswerCallbackJob ("tg.answer_callback") stops the button's spinner, with an
// optional toast. ClearButtonsJob ("tg.clear_buttons") removes a keyboard.
type AnswerCallbackJob struct {
	CallbackID string `json:"callback_id"`
	Text       string `json:"text"`
}

type ClearButtonsJob struct {
	ChatID    int64 `json:"chat_id"`
	MessageID int64 `json:"message_id"`
}

// IssueJob ("gh.create_issue"): create the GitHub issue for a request entering building.
type IssueJob struct {
	RequestID int64 `json:"request_id"`
}

var tapReplies = map[string]map[string]string{
	"client": {
		"planning":    "Theek hai! 👍 Kaam shuru ho gaya. Taiyaar hone par main aapko bataunga.",
		"queued":      "Theek hai! 👍 Ye abhi chal rahe kaam ke baad shuru hoga.",
		"spec_change": "Bataiye kya badalna hai, bol kar ya likh kar.",
		"spec_more":   "Boliye, aur kya badalna hai? Bol kar ya likh kar bataiye.",
		"cancel_ok":   "Theek hai, ye kaam nahi karenge.",
		"cancel_no":   "Theek hai, ye kaam chalta rahega.",
		"ship_ok":     "Theek hai! 🚀 Naya version bhej raha hoon.",
		"ship_change": "Bataiye kya badlav chahiye, bol kar ya likh kar.",
		"stale":       "Ye button purana hai. Naya wala dekhiye.",
	},
	"admin": {
		"planning":    "Confirmed. Creating the GitHub issue; Claude plans first…",
		"queued":      "Confirmed and queued behind the request being built.",
		"spec_change": "OK, tell me what to change.",
		"spec_more":   "OK, what else should go in this request?",
		"cancel_ok":   "Dropped.",
		"cancel_no":   "OK, keeping it.",
		"ship_ok":     "Shipping: checks, merge, tag.",
		"ship_change": "OK, what should change?",
		"stale":       "That button is outdated.",
	},
}

var tapLabels = map[string]string{"spec_ok": "✅ confirm", "spec_more": "➕ add another change", "spec_change": "✏️ change", "cancel_ok": "❌ drop/cancel", "cancel_no": "keep",
	"ship_ok": "🚀 ship the demoed version", "ship_change": "✏️ wants changes to the demo", "plan_answer": "an answer to Claude's plan"}

// handleCallback is a button tap. The transition runs in the inbox transaction, so the
// tap is applied exactly once; every message it causes is an outbox effect.
func (r *Runner) handleCallback(ctx context.Context, q *store.Q, updateID int64, cb *telegram.CallbackQuery) (bool, error) {
	if cb.From == nil {
		return false, nil
	}
	role, ok := r.Roles[cb.From.ID]
	if !ok {
		r.Log.Warn("button tap from unknown sender ignored", "tg_user_id", cb.From.ID)
		return false, q.AddEvent(ctx, fmt.Sprintf("tg:%d", cb.From.ID), "unknown_tapper", mustJSON(map[string]any{"update_id": updateID}))
	}
	key := func(k string) string { return fmt.Sprintf("%s:tg:%d", k, updateID) }
	answer := func(text string) error {
		_, err := q.OutboxEnqueue(ctx, key("answer"), "tg.answer_callback", []byte(mustJSON(AnswerCallbackJob{CallbackID: cb.ID, Text: text})))
		return err
	}
	clear := func() error {
		if cb.Message == nil {
			return nil
		}
		_, err := q.OutboxEnqueue(ctx, key("clear"), "tg.clear_buttons", []byte(mustJSON(ClearButtonsJob{ChatID: cb.Message.Chat.ID, MessageID: cb.Message.MessageID})))
		return err
	}
	token, ok := strings.CutPrefix(cb.Data, tapPrefix)
	if !ok {
		return true, answer("")
	}
	user, err := q.UpsertUser(ctx, cb.From.ID, role, cb.From.FirstName)
	if err != nil {
		return false, err
	}
	res, err := r.Lifecycle.Tap(ctx, q, token, user.ID, role)
	switch {
	case errors.Is(err, lifecycle.ErrStaleButton), errors.Is(err, store.ErrNoConfirmation), errors.Is(err, lifecycle.ErrNotAllowed):
		r.Log.Info("stale button tap", "kind", res.Kind, "request", res.Request.ID)
		if err := clear(); err != nil {
			return false, err
		}
		return true, answer(tapReplies[role]["stale"])
	case err != nil:
		return false, err
	}
	r.Log.Info("button tap", "kind", res.Kind, "request", res.Request.ID, "from", res.From, "to", res.Request.State)

	chatID := cb.From.ID
	if cb.Message != nil {
		chatID = cb.Message.Chat.ID
	}
	// The tap goes into the conversation, so the agent knows what happened.
	if _, err := q.AddMessage(ctx, store.Message{UserID: user.ID, Direction: "in", TgChatID: chatID, Kind: "buttons",
		Text: fmt.Sprintf("[tapped %s on request #%d]", tapLabels[res.Kind], res.Request.ID)}); err != nil {
		return false, err
	}
	if err := answer(""); err != nil {
		return false, err
	}
	if err := clear(); err != nil {
		return false, err
	}
	if res.Plan != nil {
		return true, r.planAnswered(ctx, q, key("plan"), chatID, user, *res.Plan)
	}
	replyKind := res.Kind
	if res.Kind == "spec_ok" {
		replyKind = res.Request.State // building | queued
	}
	if _, err := q.OutboxEnqueue(ctx, key("tapreply"), "tg.send_message",
		[]byte(mustJSON(SendText{ChatID: chatID, UserID: user.ID, Text: tapReplies[role][replyKind]}))); err != nil {
		return false, err
	}

	// Keep the admin in the loop on the client's decisions.
	if role == "client" {
		var note string
		switch {
		case res.Kind == "spec_ok" && res.Request.State == "queued":
			note = fmt.Sprintf("✅ The client confirmed request #%d %q (spec v%d). It's queued behind the one being built.", res.Request.ID, res.Request.Title, res.Request.SpecVersion)
		case res.Kind == "spec_ok":
			note = fmt.Sprintf("✅ The client confirmed request #%d %q (spec v%d). Creating the GitHub issue…", res.Request.ID, res.Request.Title, res.Request.SpecVersion)
		case res.Kind == "cancel_ok":
			note = fmt.Sprintf("❌ The client dropped request #%d %q.", res.Request.ID, res.Request.Title)
		case res.Kind == "ship_ok":
			note = fmt.Sprintf("🚀 The client approved the demo of request #%d %q (PR #%d). Shipping it.", res.Request.ID, res.Request.Title, res.Request.PRNumber)
		case res.Kind == "ship_change":
			note = fmt.Sprintf("✏️ The client wants changes to request #%d %q (PR #%d); I'll pass them to Claude.", res.Request.ID, res.Request.Title, res.Request.PRNumber)
		}
		if note != "" {
			if err := r.notifyAdmin(ctx, q, key("tapnote"), note); err != nil {
				return false, err
			}
		}
	}
	if res.Start != nil {
		if err := r.startBuild(ctx, q, *res.Start, res.Start.ID != res.Request.ID); err != nil {
			return false, err
		}
	}
	if res.Kind == "ship_ok" {
		if _, err := q.OutboxEnqueue(ctx, fmt.Sprintf("req:%d:ship:%s", res.Request.ID, res.Request.ShipSHA), "gh.ship",
			[]byte(mustJSON(ShipJob{RequestID: res.Request.ID, SHA: res.Request.ShipSHA}))); err != nil {
			return false, err
		}
	}
	return true, nil
}

// startBuild queues the issue for a request that entered building. fromQueue: it was
// waiting and just got the slot, so its creator is told it started.
func (r *Runner) startBuild(ctx context.Context, q *store.Q, req store.Request, fromQueue bool) error {
	if _, err := q.OutboxEnqueue(ctx, fmt.Sprintf("req:%d:issue", req.ID), "gh.create_issue", []byte(mustJSON(IssueJob{RequestID: req.ID}))); err != nil {
		return err
	}
	if !fromQueue {
		return nil
	}
	if err := r.notifyAdmin(ctx, q, fmt.Sprintf("req:%d:startnote", req.ID),
		fmt.Sprintf("▶️ Starting queued request #%d %q.", req.ID, req.Title)); err != nil {
		return err
	}
	u, err := q.UserByID(ctx, req.CreatedBy)
	if err != nil || u.Role != "client" {
		return nil
	}
	_, err = q.OutboxEnqueue(ctx, fmt.Sprintf("req:%d:startclient", req.ID), "tg.send_message", []byte(mustJSON(SendText{
		ChatID: u.TgUserID, UserID: u.ID, Text: fmt.Sprintf("Aapka agla kaam shuru ho gaya: %s", req.Title)})))
	return err
}

func (r *Runner) notifyAdmin(ctx context.Context, q *store.Q, key, text string) error {
	admin, err := r.adminUser(ctx, q)
	if err != nil {
		r.Log.Error("cannot notify admin", "err", err)
		return nil
	}
	_, err = q.OutboxEnqueue(ctx, key, "tg.send_message", []byte(mustJSON(SendText{ChatID: admin.TgUserID, UserID: admin.ID, Text: text})))
	return err
}

func (r *Runner) answerCallback(ctx context.Context, it store.OutboxItem) outcome {
	var p AnswerCallbackJob
	if err := json.Unmarshal(it.Payload, &p); err != nil {
		return outcome{err: err, permanent: true}
	}
	// A callback can only be answered for a short while; after a few tries, give up
	// quietly (the spinner just times out on the phone).
	if err := r.Sender.AnswerCallback(ctx, p.CallbackID, p.Text); err != nil {
		return outcome{err: err, permanent: !r.Retryable(err), maxAttempts: 3}
	}
	return outcome{}
}

func (r *Runner) clearButtons(ctx context.Context, it store.OutboxItem) outcome {
	var p ClearButtonsJob
	if err := json.Unmarshal(it.Payload, &p); err != nil {
		return outcome{err: err, permanent: true}
	}
	if err := r.Sender.ClearButtons(ctx, p.ChatID, p.MessageID); err != nil {
		return outcome{err: err, permanent: !r.Retryable(err), maxAttempts: 4}
	}
	return outcome{}
}

// ---- admin commands ----

// adminCommand handles /requests, /cancel <n> and /done <n>. ok=false: not a command
// (the text goes to the agent).
func (r *Runner) adminCommand(ctx context.Context, q *store.Q, updateID int64, admin store.User, chatID int64, text string) (handled bool, err error) {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return false, nil
	}
	cmd := strings.ToLower(strings.SplitN(fields[0], "@", 2)[0])
	reply := func(msg string) error {
		_, err := q.OutboxEnqueue(ctx, fmt.Sprintf("cmd:tg:%d", updateID), "tg.send_message",
			[]byte(mustJSON(SendText{ChatID: chatID, UserID: admin.ID, Text: msg})))
		return err
	}
	switch cmd {
	case "/requests":
		reqs, err := q.OpenRequests(ctx)
		if err != nil {
			return true, err
		}
		if len(reqs) == 0 {
			return true, reply("No open requests.")
		}
		var b strings.Builder
		for _, x := range reqs {
			fmt.Fprintf(&b, "#%d %s: %s (spec v%d)", x.ID, x.State, x.Title, x.SpecVersion)
			if x.Stalled != "" {
				b.WriteString("\n   ⏸ " + x.Stalled)
			}
			if x.PRURL != "" {
				b.WriteString("\n   " + x.PRURL)
			} else if x.IssueURL != "" {
				b.WriteString("\n   " + x.IssueURL)
			}
			b.WriteByte('\n')
		}
		return true, reply(strings.TrimSpace(b.String()))
	case "/approve":
		if len(fields) != 2 {
			return true, reply("Usage: /approve <request number>  (approves the PR's current head)")
		}
		id, err := strconv.ParseInt(strings.TrimPrefix(fields[1], "#"), 10, 64)
		if err != nil {
			return true, reply("Usage: /approve <request number>")
		}
		req, err := r.Lifecycle.Approve(ctx, q, id)
		var rej *lifecycle.Rejection
		if errors.As(err, &rej) {
			return true, reply(rej.Reason)
		}
		if err != nil {
			return true, err
		}
		msg := fmt.Sprintf("Approved PR #%d of request #%d at %.7s.", req.PRNumber, req.ID, req.HeadSHA)
		if got, resumed, err := r.Lifecycle.ResumeShip(ctx, q, id); err != nil {
			return true, err
		} else if resumed {
			msg += " The client had already tapped 🚀, so it's shipping now."
			if _, err := q.OutboxEnqueue(ctx, fmt.Sprintf("req:%d:ship:%s:approved", got.ID, got.ShipSHA), "gh.ship",
				[]byte(mustJSON(ShipJob{RequestID: got.ID, SHA: got.ShipSHA}))); err != nil {
				return true, err
			}
		}
		return true, reply(msg)
	case "/cancel", "/done":
		if len(fields) != 2 {
			return true, reply("Usage: " + cmd + " <request number>")
		}
		id, err := strconv.ParseInt(strings.TrimPrefix(fields[1], "#"), 10, 64)
		if err != nil {
			return true, reply("Usage: " + cmd + " <request number>")
		}
		to := "cancelled"
		if cmd == "/done" {
			to = "released"
		}
		req, next, err := r.Lifecycle.Close(ctx, q, id, to, "admin")
		var rej *lifecycle.Rejection
		if errors.As(err, &rej) {
			return true, reply(rej.Reason)
		}
		if err != nil {
			return true, err
		}
		msg := fmt.Sprintf("Request #%d is now %s.", req.ID, req.State)
		if next != nil {
			msg += fmt.Sprintf(" Starting #%d %q next.", next.ID, next.Title)
			if err := r.startBuild(ctx, q, *next, true); err != nil {
				return true, err
			}
		}
		if to == "cancelled" {
			if u, err := q.UserByID(ctx, req.CreatedBy); err == nil && u.Role == "client" {
				if _, err := q.OutboxEnqueue(ctx, fmt.Sprintf("req:%d:cancelclient", req.ID), "tg.send_message", []byte(mustJSON(SendText{
					ChatID: u.TgUserID, UserID: u.ID, Text: fmt.Sprintf("Harshit ne ye kaam band kar diya: %s", req.Title)}))); err != nil {
					return true, err
				}
			}
		}
		return true, reply(msg)
	}
	return false, nil
}
