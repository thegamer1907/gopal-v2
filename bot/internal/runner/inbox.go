package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/thegamer1907/gopal-v2/bot/internal/media"
	"github.com/thegamer1907/gopal-v2/bot/internal/store"
	"github.com/thegamer1907/gopal-v2/bot/internal/telegram"
)

// SendText is the payload of a "tg.send_message" outbox effect.
type SendText struct {
	ChatID int64  `json:"chat_id"`
	UserID int64  `json:"user_id"` // users.id of the recipient, for the messages log
	Text   string `json:"text"`
	// PlanHeaderFor: this is the header of request N's plan; its message ID is saved so a
	// reply to it becomes a note for the build.
	PlanHeaderFor int64 `json:"plan_header_for,omitempty"`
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
	// Force answers even if newer messages exist (a photo that only arrived after
	// retries, which the newer messages' turns didn't see).
	Force bool `json:"force,omitempty"`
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

// Fixed reply for inputs the bot can't read at all (video, sticker, location, an audio
// file…). Voice is handled when a speech provider is configured.
var notYet = map[string]string{
	"client": "Maaf kijiye, ye main nahi dekh pata. Aap likh kar, bol kar (voice note), photo ya PDF/Excel bhej sakte hain.",
	"admin":  "Can't read that kind of message. Text, voice notes, photos, PDFs, Excel/CSV and text files work.",
}

var tooBig = map[string]string{
	"client": "Ye file bahut badi hai (20 MB se zyada), main ise khol nahi pata. Kripya chhoti file ya photo bhejiye.",
	"admin":  "File too big for the Bot API (over 20 MB).",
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
	if u.CallbackQuery != nil {
		return r.handleCallback(ctx, q, u.UpdateID, u.CallbackQuery)
	}
	m := u.Message
	if m == nil || m.From == nil {
		return false, nil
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
	fetch := r.mediaFetch(m, &in)
	msgID, err := q.AddMessage(ctx, in)
	if err != nil {
		return false, err
	}
	agentJob := AgentJob{UserID: user.ID, ChatID: m.Chat.ID, Role: role, MessageID: msgID, UpdateID: u.UpdateID}

	switch in.MediaStatus {
	case "pending":
		fetch.AgentJob = agentJob
		return q.OutboxEnqueue(ctx, fmt.Sprintf("media:tg:%d", u.UpdateID), "media.fetch", []byte(mustJSON(fetch)))
	case "unsupported":
		// The agent explains (it has the caption, if any, and the conversation).
		return q.OutboxEnqueue(ctx, fmt.Sprintf("agent:tg:%d", u.UpdateID), "agent.respond", []byte(mustJSON(agentJob)))
	case "too_big":
		payload := mustJSON(SendText{ChatID: m.Chat.ID, UserID: user.ID, Text: tooBig[role]})
		return q.OutboxEnqueue(ctx, fmt.Sprintf("toobig:tg:%d", u.UpdateID), "tg.send_message", []byte(payload))
	}

	// Harshit's reply to a plan question (typed, or a voice note) is the answer to it; a
	// reply to the plan's header is a note for the build.
	planItem, planHeader, err := r.repliedPlan(ctx, q, role, m)
	if err != nil {
		return false, err
	}
	if m.Voice != nil && r.Voice != nil {
		if m.Voice.Duration > r.MaxVoiceSeconds {
			payload := mustJSON(SendText{ChatID: m.Chat.ID, UserID: user.ID, Text: tooLong[role]})
			return q.OutboxEnqueue(ctx, fmt.Sprintf("toolong:tg:%d", u.UpdateID), "tg.send_message", []byte(payload))
		}
		job := mustJSON(TranscribeJob{AgentJob: AgentJob{UserID: user.ID, ChatID: m.Chat.ID, Role: role, MessageID: msgID,
			UpdateID: u.UpdateID, ReplyMode: "voice"}, FileID: m.Voice.FileID, Seconds: m.Voice.Duration, PlanItemID: planItem, PlanHeaderFor: planHeader})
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
	if planItem != 0 && strings.TrimSpace(text) != "" {
		return true, r.answerPlanText(ctx, q, fmt.Sprintf("planreply:tg:%d", u.UpdateID), m.Chat.ID, user, planItem, text)
	}
	if planHeader != 0 && strings.TrimSpace(text) != "" {
		return true, r.addPlanNote(ctx, q, fmt.Sprintf("plannote:tg:%d", u.UpdateID), m.Chat.ID, user, planHeader, text)
	}
	if role == "admin" && strings.HasPrefix(strings.TrimSpace(text), "/") {
		if handled, err := r.adminCommand(ctx, q, u.UpdateID, user, m.Chat.ID, text); handled || err != nil {
			return handled, err
		}
	}
	if strings.HasPrefix(strings.TrimSpace(text), "/start") {
		payload := mustJSON(SendText{ChatID: m.Chat.ID, UserID: user.ID, Text: greeting[role]})
		return q.OutboxEnqueue(ctx, fmt.Sprintf("start:tg:%d", u.UpdateID), "tg.send_message", []byte(payload))
	}
	return q.OutboxEnqueue(ctx, fmt.Sprintf("agent:tg:%d", u.UpdateID), "agent.respond", []byte(mustJSON(agentJob)))
}

// repliedPlan says what Harshit's message replies to: a plan item (its ID) or a plan's
// header message (the request's ID); 0, 0 for anything else.
func (r *Runner) repliedPlan(ctx context.Context, q *store.Q, role string, m *telegram.Message) (item, header int64, err error) {
	if role != "admin" || m.ReplyTo == nil {
		return 0, 0, nil
	}
	it, err := q.PlanItemByMessage(ctx, m.Chat.ID, m.ReplyTo.MessageID)
	switch {
	case err == nil:
		return it.ID, 0, nil
	case !errors.Is(err, store.ErrNoPlanItem):
		return 0, 0, err
	}
	req, ok, err := q.RequestByPlanHeader(ctx, m.ReplyTo.MessageID)
	if err != nil || !ok {
		return 0, 0, err
	}
	return 0, req.ID, nil
}

// mediaFetch decides, before downloading, what happens to a photo/document: sets the
// message's media fields and returns the fetch job (AgentJob filled in by the caller)
// when in.MediaStatus is "pending".
func (r *Runner) mediaFetch(m *telegram.Message, in *store.Message) FetchJob {
	if m.Kind() != "photo" && m.Kind() != "document" {
		return FetchJob{}
	}
	if r.MediaDir == "" {
		return FetchJob{} // media not configured: falls through to the fixed reply
	}
	if m.Kind() == "photo" {
		p, ok := m.BestPhoto()
		if !ok {
			in.MediaStatus = "too_big"
			return FetchJob{}
		}
		in.FileID, in.MediaStatus = p.FileID, "pending"
		return FetchJob{FileID: p.FileID, Kind: media.Image}
	}
	d := m.Document
	in.FileID, in.MediaName = d.FileID, d.FileName
	kind, _ := media.Classify(d.MimeType, d.FileName)
	switch {
	case kind == "":
		in.MediaStatus = "unsupported"
	case d.FileSize > telegram.MaxDownload:
		in.MediaStatus = "too_big"
	default:
		in.MediaStatus = "pending"
	}
	return FetchJob{FileID: d.FileID, Kind: kind, Name: d.FileName}
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // only called with plain structs/maps
	}
	return string(b)
}
