// Package runner wires the bot's core loop (bot/docs/DESIGN.md §2):
//
//	Telegram poller ─► inbox (deduped) ─► worker ─► outbox (idempotent) ─► executor ─► Telegram / Claude
//
// Every input is persisted before it's acknowledged, every side effect is persisted
// before it's attempted, so a crash at any point loses nothing and repeats nothing
// (except a message send that succeeded right before a crash: Telegram has no
// idempotency key, so that one send is at-least-once).
//
// Slow work (a Claude turn) is itself an outbox job, so no SQLite transaction is held
// open while waiting on the network.
package runner

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"math/rand/v2"
	"time"

	"github.com/thegamer1907/gopal-v2/bot/internal/agent"
	"github.com/thegamer1907/gopal-v2/bot/internal/github"
	"github.com/thegamer1907/gopal-v2/bot/internal/lifecycle"
	"github.com/thegamer1907/gopal-v2/bot/internal/media"
	"github.com/thegamer1907/gopal-v2/bot/internal/speech"
	"github.com/thegamer1907/gopal-v2/bot/internal/store"
	"github.com/thegamer1907/gopal-v2/bot/internal/telegram"
)

// Roles is the allowlist: Telegram user ID → "client" | "admin". It comes from
// config and is authoritative; the users table only gives allowlisted users a row id.
type Roles map[int64]string

// Updater and Sender are the Telegram methods the runner needs (fakes in tests).
type Updater interface {
	GetUpdates(ctx context.Context, offset int64, timeout time.Duration) ([]json.RawMessage, error)
}

type Sender interface {
	SendMessage(ctx context.Context, chatID int64, text string) (int64, error)
	SendChatAction(ctx context.Context, chatID int64, action string) error
	SendVoice(ctx context.Context, chatID int64, ogg []byte, seconds int) (int64, error)
	DownloadFile(ctx context.Context, fileID string) ([]byte, error)
	CopyMessage(ctx context.Context, chatID, fromChatID, messageID int64) (int64, error)
	SendButtons(ctx context.Context, chatID int64, text string, rows [][]telegram.Button) (int64, error)
	AnswerCallback(ctx context.Context, callbackID, text string) error
	ClearButtons(ctx context.Context, chatID, messageID int64) error
	SendPhotos(ctx context.Context, chatID int64, photos []telegram.Photo) (int64, error)
}

// Preparer turns a downloaded photo/document into what the agent reads (media.Preparer).
type Preparer interface {
	Prepare(ctx context.Context, kind string, data []byte) (media.Prepared, error)
}

// Responder is the intake agent (fake in tests).
type Responder interface {
	Respond(ctx context.Context, t agent.Turn) (agent.Result, error)
	Summarize(ctx context.Context, prev string, older []agent.HistMsg) (string, agent.Usage, error)
}

type Runner struct {
	Store   *store.Store
	Roles   Roles
	Updater Updater
	Sender  Sender
	Agent   Responder
	// Voice is the speech layer; nil disables voice (voice notes get a fixed reply).
	Voice *speech.Service
	Log   *slog.Logger
	// MaxVoiceSeconds rejects longer voice notes (default 300).
	MaxVoiceSeconds int
	// VoiceRetryable classifies speech-provider errors (default: everything retryable).
	VoiceRetryable func(error) bool

	// Photos and documents (M4). MediaDir holds the prepared files (required for media;
	// without it photos/documents get a fixed "can't read" reply).
	Media    Preparer // default media.Preparer{}
	MediaDir string
	// MediaSettle delays the turn for a photo/document so an album, or a text/voice note
	// saying what it's for, is answered together (default 4s).
	MediaSettle time.Duration
	// The newest MediaKeep photos/files sent within MediaMaxAge are shown to the model
	// on each turn (defaults 5 and 2h); older ones are only described.
	MediaKeep   int
	MediaMaxAge time.Duration

	// Change requests (M5). Lifecycle is the state machine; GitHub creates issues (nil:
	// not configured, the spec is sent to the admin instead).
	Lifecycle       lifecycle.Engine
	GitHub          GitHubAPI
	GitHubRetryable func(error) bool // default github.Retryable
	// AppLogin is the GitHub App's bot login (Claude comments as the App). Only its
	// comments are read as Claude's plan; "" accepts any Bot account.
	AppLogin string
	// ReconcileEvery is the backup GitHub check for the request being built (default
	// 2 min); webhooks (Nudge) make it look sooner.
	ReconcileEvery time.Duration

	PollTimeout  time.Duration // long-poll timeout (default 30s)
	MaxAttempts  int           // outbox attempts before dead (default 8)
	InboxRetries int           // inbox processing attempts before parking (default 5)
	Backoff      func(attempt int) time.Duration
	// Retryable classifies Telegram send errors; default treats every error as retryable.
	Retryable func(error) bool

	// Conversation window: at most HistoryMax messages are sent verbatim; when more
	// have piled up since the last summary, all but the newest HistoryKeep are folded
	// into the summary.
	HistoryMax  int // default 40
	HistoryKeep int // default 20
	// TurnTimeout bounds one agent turn (default 3 minutes).
	TurnTimeout time.Duration
	// TypingEvery is the "typing…" heartbeat interval (default 4s; Telegram shows it ~5s).
	TypingEvery time.Duration

	// NoPolling: updates arrive through the Telegram webhook (AcceptUpdate), so Run
	// doesn't call getUpdates (Telegram refuses it while a webhook is set).
	NoPolling bool

	wakeWorker chan struct{}
	wakeOutbox chan struct{}
	nudge      chan struct{}
}

func (r *Runner) defaults() {
	if r.PollTimeout == 0 {
		r.PollTimeout = 30 * time.Second
	}
	if r.MaxAttempts == 0 {
		r.MaxAttempts = 8
	}
	if r.InboxRetries == 0 {
		r.InboxRetries = 5
	}
	if r.Backoff == nil {
		r.Backoff = JitteredBackoff
	}
	if r.Retryable == nil {
		r.Retryable = func(error) bool { return true }
	}
	if r.HistoryMax == 0 {
		r.HistoryMax = 40
	}
	if r.HistoryKeep == 0 {
		r.HistoryKeep = 20
	}
	if r.TurnTimeout == 0 {
		r.TurnTimeout = 3 * time.Minute
	}
	if r.TypingEvery == 0 {
		r.TypingEvery = 4 * time.Second
	}
	if r.MaxVoiceSeconds == 0 {
		r.MaxVoiceSeconds = 300
	}
	if r.VoiceRetryable == nil {
		r.VoiceRetryable = func(error) bool { return true }
	}
	if r.Lifecycle.Now == nil {
		r.Lifecycle.Now = r.Store.Now
	}
	if r.GitHubRetryable == nil {
		r.GitHubRetryable = github.Retryable
	}
	if r.Media == nil {
		r.Media = media.Preparer{}
	}
	if r.MediaSettle == 0 {
		r.MediaSettle = 4 * time.Second
	}
	if r.MediaKeep == 0 {
		r.MediaKeep = 5
	}
	if r.MediaMaxAge == 0 {
		r.MediaMaxAge = 2 * time.Hour
	}
	if r.Log == nil {
		r.Log = slog.Default()
	}
	if r.ReconcileEvery == 0 {
		r.ReconcileEvery = 2 * time.Minute
	}
	if r.wakeWorker == nil {
		r.wakeWorker = make(chan struct{}, 1)
		r.wakeOutbox = make(chan struct{}, 1)
		r.nudge = make(chan struct{}, 1)
	}
}

// Backoff is exponential: 1s, 2s, 4s … capped at 10 minutes. Deterministic, for tests;
// production uses JitteredBackoff.
func Backoff(attempt int) time.Duration {
	d := time.Duration(math.Pow(2, float64(attempt))) * time.Second
	if d <= 0 || d > 10*time.Minute {
		return 10 * time.Minute
	}
	return d
}

// JitteredBackoff adds up to +20% random jitter to Backoff so retries don't align.
func JitteredBackoff(attempt int) time.Duration {
	d := Backoff(attempt)
	return d + time.Duration(rand.Int64N(int64(d)/5+1))
}

// Run starts the poller, worker and executor and blocks until ctx is cancelled.
// It drains anything left from a previous run first.
func (r *Runner) Run(ctx context.Context) {
	r.defaults()
	done := make(chan struct{}, 4)
	go func() {
		if !r.NoPolling {
			r.pollLoop(ctx)
		}
		done <- struct{}{}
	}()
	go func() { r.loop(ctx, r.wakeWorker, r.ProcessInbox); done <- struct{}{} }()
	go func() { r.loop(ctx, r.wakeOutbox, r.RunOutbox); done <- struct{}{} }()
	go func() { r.reconcileLoop(ctx); done <- struct{}{} }()
	for range 4 {
		<-done
	}
}

// loop runs step on every wake-up and at least once a second (to pick up retries
// whose backoff has elapsed and anything left over after a crash).
func (r *Runner) loop(ctx context.Context, wake <-chan struct{}, step func(context.Context) error) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		if err := step(ctx); err != nil && ctx.Err() == nil {
			r.Log.Error("loop step failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-t.C:
		}
	}
}

func poke(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}
