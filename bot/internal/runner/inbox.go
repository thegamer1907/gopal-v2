package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/thegamer1907/gopal-v2/bot/internal/store"
	"github.com/thegamer1907/gopal-v2/bot/internal/telegram"
)

// SendText is the payload of a "tg.send_message" outbox effect.
type SendText struct {
	ChatID int64  `json:"chat_id"`
	UserID int64  `json:"user_id"` // users.id of the recipient, for the messages log
	Text   string `json:"text"`
}

// AgentJob is the payload of an "agent.respond" outbox effect: answer the user's
// conversation up to (at least) MessageID.
type AgentJob struct {
	UserID    int64  `json:"user_id"`
	ChatID    int64  `json:"chat_id"`
	Role      string `json:"role"`
	MessageID int64  `json:"message_id"` // messages.id of the inbound message that triggered it
	UpdateID  int64  `json:"update_id"`
	ReplyMode string `json:"reply_mode,omitempty"` // text | voice (voice in → voice + text out)
}

// ProcessInbox handles pending inbox items in arrival order. Each item's handling and
// its "done" mark commit in one transaction, so it is applied exactly once.
func (r *Runner) ProcessInbox(ctx context.Context) error {
	r.defaults()
	items, err := r.Store.Q().InboxPending(ctx, 50)
	if err != nil {
		return err
	}
	enqueued := false
	for _, it := range items {
		err := r.Store.Tx(ctx, func(q *store.Q) error {
			sent, err := r.handle(ctx, q, it)
			if err != nil {
				return err
			}
			enqueued = enqueued || sent
			return q.InboxDone(ctx, it.ID)
		})
		if err != nil {
			parked, ferr := r.Store.Q().InboxFailed(ctx, it.ID, err, r.InboxRetries)
			if ferr != nil {
				return ferr
			}
			lvl := "inbox item failed, will retry"
			if parked {
				lvl = "inbox item failed too often, parked"
			}
			r.Log.Error(lvl, "inbox_id", it.ID, "key", it.DedupeKey, "err", err)
			// Stop at the first failure so later inputs aren't handled out of order;
			// the next tick retries (or moves past it once parked).
			break
		}
	}
	if enqueued {
		poke(r.wakeOutbox)
	}
	return nil
}

func (r *Runner) handle(ctx context.Context, q *store.Q, it store.InboxItem) (enqueued bool, err error) {
	switch it.Source {
	case "telegram":
		return r.handleTelegram(ctx, q, it)
	default:
		return false, fmt.Errorf("no handler for source %q", it.Source)
	}
}

// /start (sent automatically when a chat is first opened) gets a fixed greeting, with no model call.
var greeting = map[string]string{
	"client": "Namaste! Main gopal app ka sahayak hoon. App me kuch kaise karna hai, puchiye — jaise \"Sales Report Excel me kaise nikale?\"",
	"admin":  "Hi Harshit. Ask me anything about gopal-v2: I answer from its docs and source.",
}

// Fixed replies for inputs the bot can't handle (yet): photos/documents arrive in M4;
// voice is handled when a speech provider is configured.
var notYet = map[string]string{
	"client": "Abhi main likha hua message aur voice note samajh pata hoon. Photo aur file samajhne ki suvidha jaldi aa rahi hai — tab tak bol kar ya likh kar bata dijiye.",
	"admin":  "Text and voice only for now: photos/documents arrive in M4 (voice needs SARVAM_API_KEY).",
}

var voiceOff = map[string]string{
	"client": "Maaf kijiye, abhi main voice note nahi sun pa raha. Kripya likh kar bhej dijiye.",
	"admin":  "Voice is off: set SARVAM_API_KEY in bot/.env and restart.",
}

var tooLong = map[string]string{
	"client": "Ye voice note bahut lamba hai. Kripya 5 minute se chhote hisson me bhejiye.",
	"admin":  "Voice note too long (limit VOICE_MAX_SECONDS); send it in shorter parts.",
}

func (r *Runner) handleTelegram(ctx context.Context, q *store.Q, it store.InboxItem) (bool, error) {
	var u telegram.Update
	if err := json.Unmarshal(it.Payload, &u); err != nil {
		return false, fmt.Errorf("decode update: %w", err)
	}
	m := u.Message
	if m == nil || m.From == nil {
		return false, nil // other update types (button taps) arrive in M5
	}
	if m.Chat.Type != "private" {
		r.Log.Info("ignoring non-private chat", "chat_type", m.Chat.Type, "update_id", u.UpdateID)
		return false, q.AddEvent(ctx, fmt.Sprintf("tg:%d", m.From.ID), "ignored_non_private_chat",
			mustJSON(map[string]any{"update_id": u.UpdateID, "chat_type": m.Chat.Type}))
	}
	role, ok := r.Roles[m.From.ID]
	if !ok {
		// Not allowlisted: log + audit, never reply.
		r.Log.Warn("message from unknown sender ignored", "tg_user_id", m.From.ID, "username", m.From.Username)
		return false, q.AddEvent(ctx, fmt.Sprintf("tg:%d", m.From.ID), "unknown_sender",
			mustJSON(map[string]any{"update_id": u.UpdateID, "username": m.From.Username, "kind": m.Kind()}))
	}
	user, err := q.UpsertUser(ctx, m.From.ID, role, m.From.FirstName)
	if err != nil {
		return false, err
	}
	text := m.Text
	if text == "" {
		text = m.Caption
	}
	in := store.Message{UserID: user.ID, Direction: "in", TgChatID: m.Chat.ID, TgMessageID: m.MessageID, Kind: m.Kind(), Text: text}
	if m.Voice != nil {
		in.Text, in.FileID, in.VoiceSecs = "", m.Voice.FileID, m.Voice.Duration // text = transcript, filled in later
	}
	msgID, err := q.AddMessage(ctx, in)
	if err != nil {
		return false, err
	}

	if m.Voice != nil && r.Voice != nil {
		if m.Voice.Duration > r.MaxVoiceSeconds {
			payload := mustJSON(SendText{ChatID: m.Chat.ID, UserID: user.ID, Text: tooLong[role]})
			return q.OutboxEnqueue(ctx, fmt.Sprintf("toolong:tg:%d", u.UpdateID), "tg.send_message", []byte(payload))
		}
		job := mustJSON(TranscribeJob{AgentJob: AgentJob{UserID: user.ID, ChatID: m.Chat.ID, Role: role, MessageID: msgID,
			UpdateID: u.UpdateID, ReplyMode: "voice"}, FileID: m.Voice.FileID, Seconds: m.Voice.Duration})
		return q.OutboxEnqueue(ctx, fmt.Sprintf("stt:tg:%d", u.UpdateID), "voice.transcribe", []byte(job))
	}
	if m.Kind() != "text" {
		reply := notYet[role]
		if m.Voice != nil {
			reply = voiceOff[role] // voice is supported but not configured
		}
		payload := mustJSON(SendText{ChatID: m.Chat.ID, UserID: user.ID, Text: reply})
		return q.OutboxEnqueue(ctx, fmt.Sprintf("notyet:tg:%d", u.UpdateID), "tg.send_message", []byte(payload))
	}
	if strings.HasPrefix(strings.TrimSpace(text), "/start") {
		payload := mustJSON(SendText{ChatID: m.Chat.ID, UserID: user.ID, Text: greeting[role]})
		return q.OutboxEnqueue(ctx, fmt.Sprintf("start:tg:%d", u.UpdateID), "tg.send_message", []byte(payload))
	}
	job := mustJSON(AgentJob{UserID: user.ID, ChatID: m.Chat.ID, Role: role, MessageID: msgID, UpdateID: u.UpdateID})
	return q.OutboxEnqueue(ctx, fmt.Sprintf("agent:tg:%d", u.UpdateID), "agent.respond", []byte(job))
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // only called with plain structs/maps
	}
	return string(b)
}
