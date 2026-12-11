package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/thegamer1907/gopal-v2/bot/internal/store"
)

// TranscribeJob ("voice.transcribe"): download a voice note, transcribe it, store the
// transcript as the message's text, then hand over to the agent (ReplyMode voice).
type TranscribeJob struct {
	AgentJob
	FileID  string `json:"file_id"`
	Seconds int    `json:"seconds"`
	// PlanItemID: the voice note replies to a plan question, so its transcript is
	// Harshit's answer (no agent turn).
	PlanItemID int64 `json:"plan_item_id,omitempty"`
	// PlanHeaderFor: it replies to request N's plan header, so it's a note for the build.
	PlanHeaderFor int64 `json:"plan_header_for,omitempty"`
}

// SpeakJob ("tg.send_voice"): synthesize a reply and send it as a voice bubble. The
// text version of the same reply is a separate effect queued right after it, so a TTS
// failure never loses the answer.
type SpeakJob struct {
	ChatID int64  `json:"chat_id"`
	UserID int64  `json:"user_id"`
	Text   string `json:"text"` // Devanagari for the client, English for the admin
	Lang   string `json:"lang"`
}

const voiceMaxAttempts = 3

var (
	notHeard = map[string]string{
		"client": "Maaf kijiye, awaaz saaf samajh nahi aayi. Kripya dobara bol kar bhejiye ya likh dijiye.",
		"admin":  "Couldn't make out any speech in that voice note.",
	}
	sttFailed = map[string]string{
		"client": "Maaf kijiye, abhi voice note samajhne me dikkat aa rahi hai. Kripya likh kar bhej dijiye — maine Harshit ko bata diya hai.",
		"admin":  "Speech-to-text failed on your voice note (see logs). Type it for now.",
	}
)

func (r *Runner) transcribe(ctx context.Context, it store.OutboxItem) outcome {
	var job TranscribeJob
	if err := json.Unmarshal(it.Payload, &job); err != nil {
		return outcome{err: fmt.Errorf("decode payload: %w", err), permanent: true}
	}
	if r.Voice == nil {
		return outcome{err: fmt.Errorf("voice disabled"), permanent: true, onDead: r.voiceGiveUp(ctx, job.AgentJob, it, sttFailed)}
	}
	stop := r.chatAction(ctx, job.ChatID, "typing")
	defer stop()

	ogg, err := r.Sender.DownloadFile(ctx, job.FileID)
	if err != nil {
		return outcome{err: fmt.Errorf("download voice note: %w", err), maxAttempts: voiceMaxAttempts,
			permanent: !r.Retryable(err), onDead: r.voiceGiveUp(ctx, job.AgentJob, it, sttFailed)}
	}
	start := time.Now()
	tr, err := r.Voice.Transcribe(ctx, ogg, time.Duration(job.Seconds)*time.Second)
	if err != nil {
		return outcome{err: fmt.Errorf("transcribe: %w", err), maxAttempts: voiceMaxAttempts,
			permanent: !r.VoiceRetryable(err), onDead: r.voiceGiveUp(ctx, job.AgentJob, it, sttFailed)}
	}
	text := strings.TrimSpace(tr.Text)
	r.Log.Info("voice note transcribed", "key", it.Key, "seconds", job.Seconds, "lang", tr.Lang,
		"chars", len([]rune(text)), "took", time.Since(start).Round(time.Millisecond).String())

	return outcome{
		result: []byte(mustJSON(map[string]any{"lang": tr.Lang, "chars": len([]rune(text))})),
		onDone: func(q *store.Q) error {
			if text == "" {
				payload := mustJSON(SendText{ChatID: job.ChatID, UserID: job.UserID, Text: notHeard[job.Role]})
				_, err := q.OutboxEnqueue(ctx, fmt.Sprintf("noheard:tg:%d", job.UpdateID), "tg.send_message", []byte(payload))
				return err
			}
			if err := q.SetTranscript(ctx, job.MessageID, text, tr.Lang); err != nil {
				return err
			}
			if job.PlanItemID != 0 {
				admin, err := q.UserByID(ctx, job.UserID)
				if err != nil {
					return err
				}
				return r.answerPlanText(ctx, q, fmt.Sprintf("planreply:tg:%d", job.UpdateID), job.ChatID, admin, job.PlanItemID, text)
			}
			if job.PlanHeaderFor != 0 {
				admin, err := q.UserByID(ctx, job.UserID)
				if err != nil {
					return err
				}
				return r.addPlanNote(ctx, q, fmt.Sprintf("plannote:tg:%d", job.UpdateID), job.ChatID, admin, job.PlanHeaderFor, text)
			}
			_, err := q.OutboxEnqueue(ctx, fmt.Sprintf("agent:tg:%d", job.UpdateID), "agent.respond", []byte(mustJSON(job.AgentJob)))
			return err
		},
	}
}

// voiceGiveUp tells the user (and, for the client, the admin) when a voice note
// couldn't be handled.
func (r *Runner) voiceGiveUp(ctx context.Context, job AgentJob, it store.OutboxItem, msgs map[string]string) func(q *store.Q) error {
	return func(q *store.Q) error {
		payload := mustJSON(SendText{ChatID: job.ChatID, UserID: job.UserID, Text: msgs[job.Role]})
		if _, err := q.OutboxEnqueue(ctx, fmt.Sprintf("sttfail:tg:%d", job.UpdateID), "tg.send_message", []byte(payload)); err != nil {
			return err
		}
		if job.Role != "client" {
			return nil
		}
		admin, err := r.adminUser(ctx, q)
		if err != nil {
			return nil
		}
		note := mustJSON(SendText{ChatID: admin.TgUserID, UserID: admin.ID,
			Text: fmt.Sprintf("⚠️ Couldn't transcribe the client's voice note (job %s); he was asked to type it.", it.Key)})
		_, err = q.OutboxEnqueue(ctx, "adminnote:"+it.Key, "tg.send_message", []byte(note))
		return err
	}
}

func (r *Runner) sendVoice(ctx context.Context, it store.OutboxItem) outcome {
	var job SpeakJob
	if err := json.Unmarshal(it.Payload, &job); err != nil {
		return outcome{err: fmt.Errorf("decode payload: %w", err), permanent: true}
	}
	if r.Voice == nil {
		return outcome{err: fmt.Errorf("voice disabled"), permanent: true}
	}
	stop := r.chatAction(ctx, job.ChatID, "record_voice")
	defer stop()
	start := time.Now()
	ogg, secs, err := r.Voice.Speak(ctx, job.Text, job.Lang)
	if err != nil {
		// Giving up is fine: the text reply is queued separately and still goes out.
		return outcome{err: fmt.Errorf("speak: %w", err), maxAttempts: voiceMaxAttempts, permanent: !r.VoiceRetryable(err)}
	}
	msgID, err := r.Sender.SendVoice(ctx, job.ChatID, ogg, secs)
	if err != nil {
		return outcome{err: err, maxAttempts: voiceMaxAttempts, permanent: !r.Retryable(err)}
	}
	r.Log.Info("voice reply sent", "key", it.Key, "seconds", secs, "bytes", len(ogg), "took", time.Since(start).Round(time.Millisecond).String())
	return outcome{
		result: []byte(mustJSON(map[string]any{"message_id": msgID, "seconds": secs})),
		// Not added to messages: the same reply is logged once as the text message, so
		// the agent's history doesn't see it twice.
		onDone: func(q *store.Q) error {
			return q.AddEvent(ctx, fmt.Sprintf("tg:%d", job.ChatID), "voice_reply_sent",
				mustJSON(map[string]any{"message_id": msgID, "seconds": secs, "key": it.Key}))
		},
	}
}

// echoPrefix is the "what I heard" line shown above a reply to a voice note.
func echoPrefix(role, transcript string) string {
	t := []rune(strings.TrimSpace(transcript))
	if len(t) > 300 {
		t = append(t[:300], '…')
	}
	if role == "admin" {
		return fmt.Sprintf("Heard: “%s”\n\n", string(t))
	}
	return fmt.Sprintf("Maine suna: “%s”\n\n", string(t))
}
