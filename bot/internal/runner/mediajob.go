package runner

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/thegamer1907/gopal-v2/bot/internal/agent"
	"github.com/thegamer1907/gopal-v2/bot/internal/media"
	"github.com/thegamer1907/gopal-v2/bot/internal/store"
)

// FetchJob ("media.fetch"): download a photo/document, prepare it for the agent
// (internal/media), store it once per distinct file, then schedule the agent turn.
type FetchJob struct {
	AgentJob
	FileID string `json:"file_id"`
	Kind   string `json:"kind"` // media.Image | PDF | Sheet | Text
	Name   string `json:"name"` // document file name ("" for photos)
}

// CopyJob ("tg.copy_message"): copy a client's photo/document into the admin chat, so
// a forwarded request arrives with the picture it's about.
type CopyJob struct {
	ChatID     int64 `json:"chat_id"`
	FromChatID int64 `json:"from_chat_id"`
	MessageID  int64 `json:"message_id"`
}

const mediaMaxAttempts = 4

func (r *Runner) fetchMedia(ctx context.Context, it store.OutboxItem) outcome {
	var job FetchJob
	if err := json.Unmarshal(it.Payload, &job); err != nil {
		return outcome{err: fmt.Errorf("decode payload: %w", err), permanent: true}
	}
	// If the download keeps failing, still answer: the agent sees "couldn't be opened".
	giveUp := func(q *store.Q) error {
		if err := q.SetMessageMedia(ctx, job.MessageID, 0, "failed", ""); err != nil {
			return err
		}
		return r.enqueueMediaTurn(ctx, q, job.AgentJob, true)
	}
	data, err := r.Sender.DownloadFile(ctx, job.FileID)
	if err != nil {
		return outcome{err: fmt.Errorf("download: %w", err), maxAttempts: mediaMaxAttempts,
			permanent: !r.Retryable(err), onDead: giveUp}
	}
	sum := sha256.Sum256(data)
	sha := hex.EncodeToString(sum[:])
	late := it.Attempts > 0

	existing, err := r.Store.Q().MediaBySHA(ctx, sha)
	if err == nil {
		r.Log.Info("media received (already stored)", "key", it.Key, "media_id", existing.ID, "kind", existing.Kind)
		return r.mediaReady(ctx, job, existing.ID, late)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return outcome{err: err, maxAttempts: mediaMaxAttempts, onDead: giveUp}
	}

	p, err := r.Media.Prepare(ctx, job.Kind, data)
	if err != nil {
		var u *media.Unsupported
		if errors.As(err, &u) {
			r.Log.Info("media unreadable", "key", it.Key, "kind", job.Kind, "reason", u.Reason)
			return outcome{
				result: []byte(mustJSON(map[string]any{"unreadable": u.Reason})),
				onDone: func(q *store.Q) error {
					if err := q.SetMessageMedia(ctx, job.MessageID, 0, "failed", ""); err != nil {
						return err
					}
					return r.enqueueMediaTurn(ctx, q, job.AgentJob, late)
				},
			}
		}
		return outcome{err: fmt.Errorf("prepare %s: %w", job.Kind, err), maxAttempts: mediaMaxAttempts, onDead: giveUp}
	}
	rel := sha + p.Ext
	if err := writeFileAtomic(filepath.Join(r.MediaDir, rel), p.Data); err != nil {
		return outcome{err: fmt.Errorf("store media: %w", err), maxAttempts: mediaMaxAttempts, onDead: giveUp}
	}
	r.Log.Info("media received", "key", it.Key, "kind", p.Kind, "bytes_in", len(data), "bytes_stored", len(p.Data), "pages", p.Pages)
	m := store.Media{SHA256: sha, Kind: p.Kind, Mime: p.Mime, FileName: job.Name, Bytes: int64(len(p.Data)), Pages: p.Pages, LocalPath: rel}
	o := r.mediaReady(ctx, job, 0, late)
	o.onDone = func(q *store.Q) error {
		saved, err := q.AddMedia(ctx, m)
		if err != nil {
			return err
		}
		if err := q.SetMessageMedia(ctx, job.MessageID, saved.ID, "ready", ""); err != nil {
			return err
		}
		return r.enqueueMediaTurn(ctx, q, job.AgentJob, late)
	}
	return o
}

func (r *Runner) mediaReady(ctx context.Context, job FetchJob, mediaID int64, late bool) outcome {
	return outcome{
		result: []byte(mustJSON(map[string]any{"media_id": mediaID})),
		onDone: func(q *store.Q) error {
			if err := q.SetMessageMedia(ctx, job.MessageID, mediaID, "ready", ""); err != nil {
				return err
			}
			return r.enqueueMediaTurn(ctx, q, job.AgentJob, late)
		},
	}
}

// enqueueMediaTurn schedules the agent turn for a photo/document a few seconds out:
// photos often come in albums, or followed by a voice note or text saying what they're
// for, and the newest message's turn answers them all together. A file that only got
// through after retries is answered even if newer messages exist (Force), since
// their turns ran without it.
func (r *Runner) enqueueMediaTurn(ctx context.Context, q *store.Q, job AgentJob, late bool) error {
	job.Force = late
	_, err := q.OutboxEnqueueAt(ctx, fmt.Sprintf("agent:tg:%d", job.UpdateID), "agent.respond", []byte(mustJSON(job)),
		r.Store.Now().Add(r.MediaSettle))
	return err
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (r *Runner) copyMessage(ctx context.Context, it store.OutboxItem) outcome {
	var job CopyJob
	if err := json.Unmarshal(it.Payload, &job); err != nil {
		return outcome{err: fmt.Errorf("decode payload: %w", err), permanent: true}
	}
	id, err := r.Sender.CopyMessage(ctx, job.ChatID, job.FromChatID, job.MessageID)
	if err != nil {
		return outcome{err: err, permanent: !r.Retryable(err), maxAttempts: 4}
	}
	return outcome{result: []byte(mustJSON(map[string]int64{"message_id": id}))}
}

// ---- history ----

// mediaLabel describes a photo/document message for the model, e.g. "[photo]" or
// "[PDF 'bill.pdf', 3 pages]".
func mediaLabel(m store.Message, md *store.Media) string {
	name := ""
	if m.MediaName != "" {
		name = fmt.Sprintf(" '%s'", m.MediaName)
	}
	what := "photo"
	if m.Kind == "document" {
		_, what = media.Classify("", m.MediaName)
		if md != nil {
			switch md.Kind {
			case media.Image:
				what = "image file"
			case media.PDF:
				what = "PDF"
			case media.Sheet:
				what = "Excel file"
			case media.Text:
				what = "text file"
			}
		}
		what += name
	}
	switch m.MediaStatus {
	case "pending":
		return fmt.Sprintf("[%s, still loading: not visible yet]", what)
	case "failed":
		return fmt.Sprintf("[%s couldn't be opened]", what)
	case "unsupported", "": // "": sent before M4, or media not configured
		return fmt.Sprintf("[sent a %s the bot can't open]", what)
	case "too_big":
		return fmt.Sprintf("[sent a %s too big to download (over 20 MB)]", what)
	}
	if md != nil && md.Kind == media.PDF && md.Pages > 0 {
		what += fmt.Sprintf(", %d pages", md.Pages)
	}
	return "[" + what + "]"
}

// history turns stored messages into the agent's view. The newest MediaKeep photos/
// files sent within MediaMaxAge are attached for the model to see; older ones are
// only described, so they don't cost tokens on every later turn.
func (r *Runner) history(ctx context.Context, ms []store.Message) []agent.HistMsg {
	attach := map[int64]bool{}
	kept := 0
	for i := len(ms) - 1; i >= 0 && kept < r.MediaKeep; i-- {
		m := ms[i]
		if m.Direction == "in" && m.MediaID != 0 && m.MediaStatus == "ready" && r.Store.Now().Sub(m.At) <= r.MediaMaxAge {
			attach[m.ID] = true
			kept++
		}
	}
	out := make([]agent.HistMsg, 0, len(ms))
	for _, m := range ms {
		h := agent.HistMsg{Role: "user", Text: m.Text}
		if m.Direction == "out" {
			h.Role = "assistant"
			out = append(out, h)
			continue
		}
		switch m.Kind {
		case "voice":
			if m.Text != "" {
				h.Text = "(voice) " + m.Text
			} else {
				h.Text = "[sent a voice note that couldn't be transcribed]"
			}
		case "photo", "document":
			var md *store.Media
			if m.MediaID != 0 {
				if got, err := r.Store.Q().MediaByID(ctx, m.MediaID); err == nil {
					md = &got
				}
			}
			label := mediaLabel(m, md)
			switch {
			case attach[m.ID] && md != nil:
				if a, err := r.attachment(*md, m.MediaName); err == nil {
					h.Attachments = []agent.Attachment{a}
				} else {
					r.Log.Warn("media file missing", "media_id", md.ID, "err", err)
					label = strings.TrimSuffix(label, "]") + " couldn't be opened]"
				}
			case md != nil && m.MediaStatus == "ready":
				label = "[earlier " + strings.TrimPrefix(label, "[") // "[earlier photo]"
				label = strings.TrimSuffix(label, "]") + ", no longer attached]"
			}
			h.Text = strings.TrimSpace(label + " " + m.Text)
		case "text", "buttons": // buttons: a logged tap, e.g. "[tapped ✅ confirm on request #1]"
		default:
			h.Text = strings.TrimSpace(fmt.Sprintf("[sent a %s, which the bot can't read] %s", m.Kind, m.Text))
		}
		out = append(out, h)
	}
	return out
}

func (r *Runner) attachment(md store.Media, name string) (agent.Attachment, error) {
	data, err := os.ReadFile(filepath.Join(r.MediaDir, md.LocalPath))
	if err != nil {
		return agent.Attachment{}, err
	}
	kind := md.Kind
	if kind == media.Sheet || kind == media.Text {
		kind = "text"
	}
	return agent.Attachment{Kind: kind, Mime: md.Mime, Data: data, Title: name}, nil
}
