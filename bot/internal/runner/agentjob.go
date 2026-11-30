package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/thegamer1907/gopal-v2/bot/internal/agent"
	"github.com/thegamer1907/gopal-v2/bot/internal/store"
	"github.com/thegamer1907/gopal-v2/bot/internal/telegram"
)

// The agent job is retried at most this many times in total: the SDK already retries
// 429/5xx twice per call, and a user shouldn't wait through 8 backoffs for a chat reply.
const agentMaxAttempts = 3

var apology = map[string]string{
	"client": "Maaf kijiye, abhi jawab dene me dikkat aa rahi hai. Thodi der baad dobara puchiye — maine Harshit ko bata diya hai.",
	"admin":  "Sorry — the agent failed on your last message (see logs). Try again in a bit.",
}

func (r *Runner) agentRespond(ctx context.Context, it store.OutboxItem) outcome {
	var job AgentJob
	if err := json.Unmarshal(it.Payload, &job); err != nil {
		return outcome{err: fmt.Errorf("decode payload: %w", err), permanent: true}
	}
	q := r.Store.Q()

	// Dad often sends several short messages in a row. Only the job for the newest one
	// answers; it sees all of them in its history. Only messages that start agent jobs
	// count (text, and voice notes once transcribed).
	latest, err := q.LatestAnswerableInbound(ctx, job.UserID)
	if err != nil {
		return outcome{err: err}
	}
	if latest > job.MessageID {
		r.Log.Info("agent job superseded by a newer message", "key", it.Key, "latest_message_id", latest)
		return outcome{result: []byte(`{"superseded":true}`)}
	}

	stopTyping := r.typing(ctx, job.ChatID)
	defer stopTyping()

	turnCtx, cancel := context.WithTimeout(ctx, r.TurnTimeout)
	defer cancel()

	summary, history, err := r.conversation(turnCtx, job)
	if err != nil {
		return r.agentFailure(ctx, job, it, err)
	}
	mode := job.ReplyMode
	if mode == "" || (mode == "voice" && r.Voice == nil) {
		mode = "text"
	}
	res, err := r.Agent.Respond(turnCtx, agent.Turn{
		UserRole: job.Role, Summary: summary, History: history, ReplyMode: mode, Now: r.Store.Now(),
	})
	r.recordUsage(ctx, job.UserID, res.Usage)
	if err != nil {
		return r.agentFailure(ctx, job, it, err)
	}
	r.Log.Info("agent replied", "key", it.Key, "iterations", res.Iterations, "role", job.Role)

	text := res.Reply.Text
	if res.Reply.EchoTranscript && mode == "voice" {
		// Show what was heard, so a mis-hearing is caught early.
		if m, err := q.MessageByID(ctx, job.MessageID); err == nil && m.Kind == "voice" && m.Text != "" {
			text = echoPrefix(job.Role, m.Text) + text
		}
	}
	chunks := telegram.SplitText(text, telegram.MaxText-96)
	return outcome{
		result: []byte(mustJSON(map[string]any{"iterations": res.Iterations, "chunks": len(chunks), "mode": mode})),
		onDone: func(q *store.Q) error {
			// Voice first: outbox runs in order, so the bubble arrives before the text.
			if mode == "voice" {
				speak, lang := res.Reply.Text, "en-IN"
				if job.Role == "client" {
					lang = "hi-IN"
					if d := strings.TrimSpace(res.Reply.Devanagari); d != "" {
						speak = d
					}
				}
				payload := mustJSON(SpeakJob{ChatID: job.ChatID, UserID: job.UserID, Text: speak, Lang: lang})
				if _, err := q.OutboxEnqueue(ctx, fmt.Sprintf("voice:tg:%d", job.UpdateID), "tg.send_voice", []byte(payload)); err != nil {
					return err
				}
			}
			for i, c := range chunks {
				payload := mustJSON(SendText{ChatID: job.ChatID, UserID: job.UserID, Text: c})
				if _, err := q.OutboxEnqueue(ctx, fmt.Sprintf("reply:tg:%d:%d", job.UpdateID, i), "tg.send_message", []byte(payload)); err != nil {
					return err
				}
			}
			if len(res.AdminNotes) == 0 {
				return nil
			}
			admin, err := r.adminUser(ctx, q)
			if err != nil {
				return err
			}
			for i, n := range res.AdminNotes {
				payload := mustJSON(SendText{ChatID: admin.TgUserID, UserID: admin.ID, Text: "📝 From the client: " + n})
				if _, err := q.OutboxEnqueue(ctx, fmt.Sprintf("note:tg:%d:%d", job.UpdateID, i), "tg.send_message", []byte(payload)); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

// conversation loads the summary and the verbatim message window, first folding older
// messages into the summary when too many have piled up.
func (r *Runner) conversation(ctx context.Context, job AgentJob) (string, []agent.HistMsg, error) {
	q := r.Store.Q()
	summary, upto, err := q.LatestSummary(ctx, job.UserID)
	if err != nil {
		return "", nil, err
	}
	msgs, err := q.MessagesAfter(ctx, job.UserID, upto)
	if err != nil {
		return "", nil, err
	}
	if len(msgs) > r.HistoryMax {
		older := msgs[:len(msgs)-r.HistoryKeep]
		newSummary, u, err := r.Agent.Summarize(ctx, summary, toHist(older))
		r.recordUsage(ctx, job.UserID, []agent.Usage{u})
		if err != nil {
			// Not fatal: answer with a truncated window and try summarizing next turn.
			r.Log.Warn("summarize failed; using truncated history", "err", err)
		} else {
			if err := q.AddSummary(ctx, job.UserID, older[len(older)-1].ID, newSummary); err != nil {
				return "", nil, err
			}
			summary = newSummary
		}
		msgs = msgs[len(msgs)-r.HistoryKeep:]
	}
	return summary, toHist(msgs), nil
}

func toHist(ms []store.Message) []agent.HistMsg {
	out := make([]agent.HistMsg, 0, len(ms))
	for _, m := range ms {
		role := "user"
		if m.Direction == "out" {
			role = "assistant"
		}
		text := m.Text
		switch {
		case m.Direction == "in" && m.Kind == "voice" && m.Text != "":
			text = "(voice) " + m.Text
		case m.Direction == "in" && m.Kind == "voice":
			text = "[sent a voice note that couldn't be transcribed]"
		case m.Direction == "in" && m.Kind != "text":
			text = fmt.Sprintf("[sent a %s, which the bot can't read yet] %s", m.Kind, m.Text)
		}
		out = append(out, agent.HistMsg{Role: role, Text: text})
	}
	return out
}

func (r *Runner) recordUsage(ctx context.Context, userID int64, us []agent.Usage) {
	for _, u := range us {
		if u.Model == "" {
			continue
		}
		if err := r.Store.Q().AddUsage(ctx, store.LLMUsage{
			Route: u.Route, Model: u.Model, UserID: userID, MessageID: u.MessageID,
			InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite, CostUSD: u.CostUSD,
		}); err != nil {
			r.Log.Error("record llm usage", "err", err)
		}
		r.Log.Info("llm call", "route", u.Route, "model", u.Model, "in", u.InputTokens, "out", u.OutputTokens,
			"cache_read", u.CacheRead, "cache_write", u.CacheWrite, "cost_usd", fmt.Sprintf("%.4f", u.CostUSD))
	}
}

// agentFailure decides retry vs give-up. Giving up sends the user an apology and, for
// the client, a note to the admin.
func (r *Runner) agentFailure(ctx context.Context, job AgentJob, it store.OutboxItem, err error) outcome {
	o := outcome{err: err, maxAttempts: agentMaxAttempts, permanent: !agentRetryable(err)}
	o.onDead = func(q *store.Q) error {
		payload := mustJSON(SendText{ChatID: job.ChatID, UserID: job.UserID, Text: apology[job.Role]})
		if _, err := q.OutboxEnqueue(ctx, fmt.Sprintf("apology:tg:%d", job.UpdateID), "tg.send_message", []byte(payload)); err != nil {
			return err
		}
		if job.Role != "client" {
			return nil
		}
		admin, aerr := r.adminUser(ctx, q)
		if aerr != nil {
			r.Log.Error("cannot notify admin", "err", aerr)
			return nil
		}
		note := fmt.Sprintf("⚠️ Agent failed to answer Papa (job %s): %v", it.Key, err)
		payload = mustJSON(SendText{ChatID: admin.TgUserID, UserID: admin.ID, Text: note})
		_, err := q.OutboxEnqueue(ctx, fmt.Sprintf("adminnote:%s", it.Key), "tg.send_message", []byte(payload))
		return err
	}
	return o
}

func (r *Runner) adminUser(ctx context.Context, q *store.Q) (store.User, error) {
	for tgID, role := range r.Roles {
		if role == "admin" {
			return q.UpsertUser(ctx, tgID, "admin", "")
		}
	}
	return store.User{}, errors.New("no admin configured")
}

// agentRetryable: transient API/network trouble is retried; model-side outcomes
// (refusal, iteration cap, unusable output) and 4xx request errors are not.
func agentRetryable(err error) bool {
	switch {
	case errors.Is(err, agent.ErrRefused), errors.Is(err, agent.ErrIterationCap),
		errors.Is(err, agent.ErrInvalidOutput), errors.Is(err, agent.ErrEmptyHistory):
		return false
	}
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		s := apiErr.StatusCode
		return s == http.StatusTooManyRequests || s == http.StatusRequestTimeout || s == http.StatusConflict || s >= 500
	}
	return true // network errors, timeouts
}

// typing shows "typing…" until the returned stop func is called.
func (r *Runner) typing(ctx context.Context, chatID int64) (stop func()) {
	return r.chatAction(ctx, chatID, "typing")
}

// chatAction repeats a chat action (typing, record_voice, …) until stop is called.
func (r *Runner) chatAction(ctx context.Context, chatID int64, action string) (stop func()) {
	tctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(r.TypingEvery)
		defer t.Stop()
		for {
			if err := r.Sender.SendChatAction(tctx, chatID, action); err != nil && tctx.Err() == nil {
				r.Log.Debug("sendChatAction failed", "err", err)
			}
			select {
			case <-tctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	return func() { cancel(); <-done }
}
