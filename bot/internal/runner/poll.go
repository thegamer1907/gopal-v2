package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/thegamer1907/gopal-v2/bot/internal/telegram"
)

const offsetKey = "telegram.offset"

// PollOnce fetches one batch of updates and stores each in the inbox before moving the
// offset past it. If we crash in between, Telegram resends and the inbox dedupes.
func (r *Runner) PollOnce(ctx context.Context) error {
	r.defaults()
	q := r.Store.Q()
	var offset int64
	if v, ok, err := q.Setting(ctx, offsetKey); err != nil {
		return err
	} else if ok {
		offset, _ = strconv.ParseInt(v, 10, 64)
	}
	ups, err := r.Updater.GetUpdates(ctx, offset, r.PollTimeout)
	if err != nil {
		return err
	}
	if len(ups) == 0 {
		return nil
	}
	next := offset
	for _, raw := range ups {
		id, err := telegram.UpdateID(raw)
		if err != nil {
			r.Log.Warn("skipping undecodable update", "err", err)
			continue
		}
		if _, err := q.InboxAdd(ctx, "telegram", fmt.Sprintf("tg:%d", id), raw); err != nil {
			return err // offset not advanced → this batch is re-fetched
		}
		if id+1 > next {
			next = id + 1
		}
	}
	if err := q.SetSetting(ctx, offsetKey, strconv.FormatInt(next, 10)); err != nil {
		return err
	}
	poke(r.wakeWorker)
	return nil
}

// AcceptUpdate stores one update Telegram posted to the webhook (M8), the same way a
// polled one is stored. A redelivered update is deduped by the inbox (tg:<update_id>).
// An error means it wasn't stored: the webhook answers 500 and Telegram retries.
func (r *Runner) AcceptUpdate(ctx context.Context, raw json.RawMessage) error {
	r.defaults()
	id, err := telegram.UpdateID(raw)
	if err != nil || id <= 0 {
		r.Log.Warn("skipping webhook body without an update_id", "err", err)
		return nil // retrying won't help
	}
	if _, err := r.Store.Q().InboxAdd(ctx, "telegram", fmt.Sprintf("tg:%d", id), raw); err != nil {
		return err
	}
	poke(r.wakeWorker)
	return nil
}

func (r *Runner) pollLoop(ctx context.Context) {
	failures := 0
	for ctx.Err() == nil {
		if err := r.PollOnce(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			failures++
			wait := r.Backoff(min(failures, 6)) // cap ~1 min between polls while Telegram is down
			r.Log.Warn("telegram poll failed", "err", err, "retry_in", wait.String())
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			continue
		}
		failures = 0
	}
}
