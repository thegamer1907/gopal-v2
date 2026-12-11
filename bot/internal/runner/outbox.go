package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/thegamer1907/gopal-v2/bot/internal/store"
	"github.com/thegamer1907/gopal-v2/bot/internal/telegram"
)

// RunOutbox executes every due outbox effect once. Failures are rescheduled with
// backoff; permanent failures, or too many attempts, mark the effect dead.
func (r *Runner) RunOutbox(ctx context.Context) error {
	r.defaults()
	due, err := r.Store.Q().OutboxDue(ctx, 20)
	if err != nil {
		return err
	}
	for _, it := range due {
		if ctx.Err() != nil {
			return nil
		}
		if err := r.execute(ctx, it); err != nil {
			return err
		}
	}
	return nil
}

// outcome is what one attempt of an effect produced.
type outcome struct {
	result      []byte
	onDone      func(q *store.Q) error // extra writes committed with the "done" mark
	err         error
	permanent   bool                   // don't retry err
	maxAttempts int                    // 0 = Runner.MaxAttempts
	onDead      func(q *store.Q) error // compensating writes when the effect gives up
	retryAfter  time.Duration          // minimum wait before the next attempt
}

var errUnknownKind = errors.New("unknown outbox kind")

func (r *Runner) execute(ctx context.Context, it store.OutboxItem) error {
	var o outcome
	switch it.Kind {
	case "tg.send_message":
		o = r.sendMessage(ctx, it)
	case "agent.respond":
		o = r.agentRespond(ctx, it)
	case "voice.transcribe":
		o = r.transcribe(ctx, it)
	case "tg.send_voice":
		o = r.sendVoice(ctx, it)
	case "media.fetch":
		o = r.fetchMedia(ctx, it)
	case "tg.copy_message":
		o = r.copyMessage(ctx, it)
	case "tg.send_buttons":
		o = r.sendButtons(ctx, it)
	case "tg.answer_callback":
		o = r.answerCallback(ctx, it)
	case "tg.clear_buttons":
		o = r.clearButtons(ctx, it)
	case "gh.create_issue":
		o = r.createIssue(ctx, it)
	case "demo.send":
		o = r.sendDemo(ctx, it)
	case "tg.send_photos":
		o = r.sendPhotos(ctx, it)
	case "gh.comment":
		o = r.postComment(ctx, it)
	case "gh.ship":
		o = r.ship(ctx, it)
	case "gh.release":
		o = r.release(ctx, it)
	case "noop": // a marker: "this was handled"
	default:
		o = outcome{err: fmt.Errorf("%w %q", errUnknownKind, it.Kind), permanent: true}
	}

	if o.err == nil {
		err := r.Store.Tx(ctx, func(q *store.Q) error {
			if err := q.OutboxDone(ctx, it.ID, o.result); err != nil {
				return err
			}
			if o.onDone != nil {
				return o.onDone(q)
			}
			return nil
		})
		if err == nil {
			poke(r.wakeOutbox) // onDone may have enqueued follow-ups
		}
		return err
	}

	if ctx.Err() != nil {
		return nil // shutting down; this attempt doesn't count
	}
	attempt := it.Attempts + 1
	max := o.maxAttempts
	if max == 0 {
		max = r.MaxAttempts
	}
	if o.permanent || attempt >= max {
		r.Log.Error("outbox effect dead", "key", it.Key, "kind", it.Kind, "attempts", attempt, "err", o.err)
		return r.Store.Tx(ctx, func(q *store.Q) error {
			if err := q.OutboxDead(ctx, it.ID, o.err); err != nil {
				return err
			}
			if o.onDead != nil {
				return o.onDead(q)
			}
			return nil
		})
	}
	wait := max64(r.Backoff(attempt-1), o.retryAfter)
	r.Log.Warn("outbox effect failed, retrying", "key", it.Key, "attempt", attempt, "retry_in", wait.String(), "err", o.err)
	return r.Store.Q().OutboxRetry(ctx, it.ID, r.Store.Now().Add(wait), o.err)
}

func (r *Runner) sendMessage(ctx context.Context, it store.OutboxItem) outcome {
	var p SendText
	if err := json.Unmarshal(it.Payload, &p); err != nil {
		return outcome{err: fmt.Errorf("decode payload: %w", err), permanent: true}
	}
	msgID, err := r.Sender.SendMessage(ctx, p.ChatID, p.Text)
	if err != nil {
		o := outcome{err: err, permanent: !r.Retryable(err)}
		var ae *telegram.APIError
		if errors.As(err, &ae) {
			o.retryAfter = ae.RetryAfter
		}
		return o
	}
	return outcome{
		result: []byte(mustJSON(map[string]int64{"message_id": msgID})),
		onDone: func(q *store.Q) error {
			if p.PlanHeaderFor != 0 {
				if err := q.SetRequestBuild(ctx, p.PlanHeaderFor, map[string]any{"plan_header_msg": msgID}); err != nil {
					return err
				}
			}
			_, err := q.AddMessage(ctx, store.Message{
				UserID: p.UserID, Direction: "out", TgChatID: p.ChatID, TgMessageID: msgID, Kind: "text", Text: p.Text,
			})
			return err
		},
	}
}

func max64(a, b time.Duration) time.Duration {
	if a > b {
		return a
	}
	return b
}
