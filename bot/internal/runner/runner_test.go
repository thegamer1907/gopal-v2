package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/thegamer1907/gopal-v2/bot/internal/agent"
	"github.com/thegamer1907/gopal-v2/bot/internal/speech"
	"github.com/thegamer1907/gopal-v2/bot/internal/store"
	"github.com/thegamer1907/gopal-v2/bot/internal/telegram"
)

const (
	clientID   = 111
	adminID    = 222
	strangerID = 999
)

// fakeTG serves scripted getUpdates batches and records sendMessage calls.
type fakeTG struct {
	mu       sync.Mutex
	batches  [][]json.RawMessage
	offsets  []int64
	sent     []SendText
	failures []error // consumed one per SendMessage call before succeeding
	actions  []string
	voices   []SendText // SendVoice calls: Text holds the ogg bytes as a string
	order    []string   // "text"/"voice" in send order
}

func (f *fakeTG) SendVoice(_ context.Context, chatID int64, ogg []byte, seconds int) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.voices = append(f.voices, SendText{ChatID: chatID, Text: string(ogg)})
	f.order = append(f.order, "voice")
	return 2000, nil
}

func (f *fakeTG) DownloadFile(_ context.Context, fileID string) ([]byte, error) {
	return []byte("OGG:" + fileID), nil
}

func (f *fakeTG) SendChatAction(_ context.Context, chatID int64, action string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actions = append(f.actions, action)
	return nil
}

// fakeAgent answers "<role>: <last user text>" (so M1's echo expectations still
// describe the plumbing) and records every turn. errs are returned first, in order.
type fakeAgent struct {
	mu        sync.Mutex
	turns     []agent.Turn
	errs      []error
	summaries [][]agent.HistMsg
	notes     []string // returned as AdminNotes on the next successful turn
	echo      bool     // set Reply.EchoTranscript
	dev       string   // Reply.Devanagari
}

func (a *fakeAgent) Respond(_ context.Context, t agent.Turn) (agent.Result, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.turns = append(a.turns, t)
	u := []agent.Usage{{Route: "respond", Model: "claude-sonnet-5-5", InputTokens: 10, OutputTokens: 2, CostUSD: 0.001}}
	if len(a.errs) > 0 {
		err := a.errs[0]
		a.errs = a.errs[1:]
		return agent.Result{Usage: u}, err
	}
	last := t.History[len(t.History)-1].Text
	notes := a.notes
	a.notes = nil
	return agent.Result{Reply: agent.Reply{Text: t.UserRole + ": " + last, Devanagari: a.dev, EchoTranscript: a.echo},
		Usage: u, Iterations: 1, AdminNotes: notes}, nil
}

func (a *fakeAgent) Summarize(_ context.Context, prev string, older []agent.HistMsg) (string, agent.Usage, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.summaries = append(a.summaries, older)
	return fmt.Sprintf("summary of %d messages", len(older)), agent.Usage{Route: "summarize", Model: "claude-sonnet-5-5"}, nil
}

func (f *fakeTG) GetUpdates(_ context.Context, offset int64, _ time.Duration) ([]json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.offsets = append(f.offsets, offset)
	if len(f.batches) == 0 {
		return nil, nil
	}
	b := f.batches[0]
	f.batches = f.batches[1:]
	return b, nil
}

func (f *fakeTG) SendMessage(_ context.Context, chatID int64, text string) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.failures) > 0 {
		err := f.failures[0]
		f.failures = f.failures[1:]
		return 0, err
	}
	f.sent = append(f.sent, SendText{ChatID: chatID, Text: text})
	f.order = append(f.order, "text")
	return int64(1000 + len(f.sent)), nil
}

func update(id, from int64, chatType, text string) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(
		`{"update_id":%d,"message":{"message_id":%d,"from":{"id":%d,"first_name":"U%d","username":"u%d"},"chat":{"id":%d,"type":%q},"text":%q}}`,
		id, id*10, from, from, from, from, chatType, text))
}

type env struct {
	t   *testing.T
	s   *store.Store
	tg  *fakeTG
	ag  *fakeAgent
	now time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	s, err := store.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	e := &env{t: t, s: s, tg: &fakeTG{}, ag: &fakeAgent{}, now: time.UnixMilli(1_700_000_000_000)}
	s.Now = func() time.Time { return e.now }
	return e
}

// runner returns a fresh Runner over the same store, i.e. what a restart looks like.
func (e *env) runner() *Runner {
	return &Runner{
		Store: e.s, Roles: Roles{clientID: "client", adminID: "admin"},
		Updater: e.tg, Sender: e.tg, Agent: e.ag,
		Log:       slog.New(slog.NewTextHandler(io.Discard, nil)),
		Backoff:   Backoff,
		Retryable: telegram.Retryable,
	}
}

func (e *env) cycle(r *Runner) {
	e.t.Helper()
	ctx := context.Background()
	if err := r.PollOnce(ctx); err != nil {
		e.t.Fatal(err)
	}
	if err := r.ProcessInbox(ctx); err != nil {
		e.t.Fatal(err)
	}
	e.drain(r)
}

// drain runs the outbox until nothing is due (an agent job enqueues its reply).
func (e *env) drain(r *Runner) {
	e.t.Helper()
	ctx := context.Background()
	for range 10 {
		if err := r.RunOutbox(ctx); err != nil {
			e.t.Fatal(err)
		}
		due, _ := e.s.Q().OutboxDue(ctx, 1)
		if len(due) == 0 {
			return
		}
	}
	e.t.Fatal("outbox never drained")
}

func (e *env) count(table string) int {
	n, err := e.s.Q().Count(context.Background(), table)
	if err != nil {
		e.t.Fatal(err)
	}
	return n
}

func TestEchoAllowlistAndIgnores(t *testing.T) {
	e := newEnv(t)
	e.tg.batches = [][]json.RawMessage{{
		update(1, clientID, "private", "namaste"),
		update(2, adminID, "private", "hello"),
		update(3, strangerID, "private", "who are you"),
		update(4, clientID, "group", "in a group"),
	}}
	e.cycle(e.runner())

	want := []SendText{{ChatID: clientID, Text: "client: namaste"}, {ChatID: adminID, Text: "admin: hello"}}
	if len(e.tg.sent) != len(want) {
		t.Fatalf("sent %+v, want %+v", e.tg.sent, want)
	}
	for i := range want {
		if e.tg.sent[i] != want[i] {
			t.Errorf("sent[%d] = %+v, want %+v", i, e.tg.sent[i], want[i])
		}
	}
	if n := e.count("users"); n != 2 {
		t.Errorf("users = %d; stranger must not get a row", n)
	}
	if n := e.count("events"); n != 2 { // unknown_sender + ignored_non_private_chat
		t.Errorf("events = %d, want 2", n)
	}
	if n := e.count("messages"); n != 4 { // 2 in + 2 out
		t.Errorf("messages = %d, want 4", n)
	}
	// Offset moved past the batch.
	v, _, _ := e.s.Q().Setting(context.Background(), offsetKey)
	if v != strconv.Itoa(5) {
		t.Errorf("offset = %s, want 5", v)
	}
}

func TestRedeliveredUpdateIsHandledOnce(t *testing.T) {
	e := newEnv(t)
	e.tg.batches = [][]json.RawMessage{
		{update(7, clientID, "private", "ek")},
		{update(7, clientID, "private", "ek")}, // e.g. we crashed before saving the offset
	}
	r := e.runner()
	e.cycle(r)
	e.cycle(r)
	if len(e.tg.sent) != 1 {
		t.Fatalf("sent %d messages, want 1", len(e.tg.sent))
	}
}

func TestRestartAfterPollBeforeProcessing(t *testing.T) {
	e := newEnv(t)
	e.tg.batches = [][]json.RawMessage{{update(1, clientID, "private", "pehla")}}
	if err := e.runner().PollOnce(context.Background()); err != nil { // crash right after storing
		t.Fatal(err)
	}
	e.cycle(e.runner()) // new process
	if len(e.tg.sent) != 1 || e.tg.sent[0].Text != "client: pehla" {
		t.Fatalf("sent %+v", e.tg.sent)
	}
}

func TestRestartAfterProcessingBeforeSend(t *testing.T) {
	e := newEnv(t)
	e.tg.batches = [][]json.RawMessage{{update(1, clientID, "private", "doosra")}}
	r := e.runner()
	ctx := context.Background()
	r.PollOnce(ctx)
	r.ProcessInbox(ctx) // effect is in the outbox; crash before executing it
	r2 := e.runner()
	e.cycle(r2)
	e.cycle(r2)
	if len(e.tg.sent) != 1 {
		t.Fatalf("sent %d, want exactly 1", len(e.tg.sent))
	}
}

func TestRetryWithBackoffThenSuccess(t *testing.T) {
	e := newEnv(t)
	e.tg.batches = [][]json.RawMessage{{update(1, clientID, "private", "retry")}}
	e.tg.failures = []error{
		&telegram.APIError{Method: "sendMessage", Code: 502, Description: "Bad Gateway"},
		errors.New("connection reset"),
	}
	r := e.runner()
	ctx := context.Background()
	e.cycle(r) // agent answers; send attempt 1 fails → retry in 1s
	r.RunOutbox(ctx)
	if len(e.tg.sent) != 0 {
		t.Fatal("retried before backoff elapsed")
	}
	e.now = e.now.Add(time.Second)
	r.RunOutbox(ctx) // attempt 2 fails → retry in 2s
	e.now = e.now.Add(time.Second)
	r.RunOutbox(ctx)
	if len(e.tg.sent) != 0 {
		t.Fatal("retried before the 2s backoff elapsed")
	}
	e.now = e.now.Add(time.Second)
	r.RunOutbox(ctx) // attempt 3 succeeds
	if len(e.tg.sent) != 1 {
		t.Fatalf("sent %d, want 1", len(e.tg.sent))
	}
	st, att, _, _ := e.s.Q().OutboxStatus(ctx, "reply:tg:1:0")
	if st != "done" || att != 3 {
		t.Fatalf("status=%s attempts=%d", st, att)
	}
}

func TestRetryAfterIsHonoured(t *testing.T) {
	e := newEnv(t)
	e.tg.batches = [][]json.RawMessage{{update(1, clientID, "private", "x")}}
	e.tg.failures = []error{&telegram.APIError{Code: 429, RetryAfter: 30 * time.Second}}
	r := e.runner()
	e.cycle(r)
	e.now = e.now.Add(29 * time.Second)
	r.RunOutbox(context.Background())
	if len(e.tg.sent) != 0 {
		t.Fatal("sent before retry_after")
	}
	e.now = e.now.Add(time.Second)
	r.RunOutbox(context.Background())
	if len(e.tg.sent) != 1 {
		t.Fatal("not sent after retry_after")
	}
}

func TestPermanentErrorGoesDead(t *testing.T) {
	e := newEnv(t)
	e.tg.batches = [][]json.RawMessage{{update(1, clientID, "private", "x")}}
	e.tg.failures = []error{&telegram.APIError{Code: 403, Description: "Forbidden: bot was blocked by the user"}}
	e.cycle(e.runner())
	st, att, le, _ := e.s.Q().OutboxStatus(context.Background(), "reply:tg:1:0")
	if st != "dead" || att != 1 || le == "" {
		t.Fatalf("status=%s attempts=%d lastErr=%q", st, att, le)
	}
}

func TestMaxAttemptsGoesDead(t *testing.T) {
	e := newEnv(t)
	e.tg.batches = [][]json.RawMessage{{update(1, clientID, "private", "x")}}
	for range 10 {
		e.tg.failures = append(e.tg.failures, errors.New("timeout"))
	}
	r := e.runner()
	r.MaxAttempts = 3
	e.cycle(r)
	for range 5 {
		e.now = e.now.Add(time.Hour)
		r.RunOutbox(context.Background())
	}
	st, att, _, _ := e.s.Q().OutboxStatus(context.Background(), "reply:tg:1:0")
	if st != "dead" || att != 3 {
		t.Fatalf("status=%s attempts=%d, want dead after 3", st, att)
	}
}

func TestBackoffSchedule(t *testing.T) {
	want := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second}
	for i, w := range want {
		if got := Backoff(i); got != w {
			t.Errorf("Backoff(%d) = %v, want %v", i, got, w)
		}
	}
	if Backoff(30) != 10*time.Minute || Backoff(100) != 10*time.Minute {
		t.Error("backoff must cap at 10m")
	}
	for i := range 12 {
		b, j := Backoff(i), JitteredBackoff(i)
		if j < b || j > b+b/5 {
			t.Errorf("JitteredBackoff(%d) = %v outside [%v, %v]", i, j, b, b+b/5)
		}
	}
}

func TestRunShutsDownCleanly(t *testing.T) {
	e := newEnv(t)
	e.s.Now = time.Now
	e.tg.batches = [][]json.RawMessage{{update(1, clientID, "private", "live")}}
	r := e.runner()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		e.tg.mu.Lock()
		n := len(e.tg.sent)
		e.tg.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
	if len(e.tg.sent) != 1 {
		t.Fatalf("live loop sent %d, want 1", len(e.tg.sent))
	}
}

func TestBurstOfMessagesGetsOneAnswer(t *testing.T) {
	e := newEnv(t)
	e.tg.batches = [][]json.RawMessage{{
		update(1, clientID, "private", "suniye"),
		update(2, clientID, "private", "ek sawaal tha"),
		update(3, clientID, "private", "Final Rate kya hai?"),
	}}
	e.cycle(e.runner())
	if len(e.ag.turns) != 1 {
		t.Fatalf("agent called %d times, want 1 (older jobs superseded)", len(e.ag.turns))
	}
	if h := e.ag.turns[0].History; len(h) != 3 || h[0].Text != "suniye" || h[2].Text != "Final Rate kya hai?" {
		t.Fatalf("history = %+v", h)
	}
	if len(e.tg.sent) != 1 || e.tg.sent[0].Text != "client: Final Rate kya hai?" {
		t.Fatalf("sent = %+v", e.tg.sent)
	}
	if len(e.tg.actions) == 0 || e.tg.actions[0] != "typing" {
		t.Errorf("no typing indicator: %v", e.tg.actions)
	}
	if n := e.count("llm_usage"); n != 1 {
		t.Errorf("llm_usage rows = %d, want 1", n)
	}
}

func TestConversationContextAcrossTurns(t *testing.T) {
	e := newEnv(t)
	r := e.runner()
	e.tg.batches = [][]json.RawMessage{{update(1, clientID, "private", "pehla")}}
	e.cycle(r)
	e.tg.batches = [][]json.RawMessage{{update(2, clientID, "private", "doosra")}}
	e.cycle(r)
	h := e.ag.turns[1].History
	want := []agent.HistMsg{{Role: "user", Text: "pehla"}, {Role: "assistant", Text: "client: pehla"}, {Role: "user", Text: "doosra"}}
	if fmt.Sprint(h) != fmt.Sprint(want) {
		t.Fatalf("history = %+v, want %+v", h, want)
	}
	if e.ag.turns[1].UserRole != "client" || e.ag.turns[1].ReplyMode != "text" {
		t.Fatalf("turn = %+v", e.ag.turns[1])
	}
}

func TestNonTextGetsFixedReplyWithoutAgent(t *testing.T) {
	e := newEnv(t)
	e.tg.batches = [][]json.RawMessage{{json.RawMessage(fmt.Sprintf(
		`{"update_id":5,"message":{"message_id":50,"from":{"id":%d},"chat":{"id":%d,"type":"private"},"voice":{"file_id":"x","duration":4}}}`,
		clientID, clientID))}}
	e.cycle(e.runner())
	if len(e.ag.turns) != 0 {
		t.Fatal("agent should not run for voice in M2")
	}
	if len(e.tg.sent) != 1 || e.tg.sent[0].Text != voiceOff["client"] {
		t.Fatalf("sent = %+v", e.tg.sent)
	}
}

func TestTextThenVoiceStillAnswersText(t *testing.T) {
	e := newEnv(t)
	e.tg.batches = [][]json.RawMessage{{
		update(1, clientID, "private", "Sales Report kahan hai?"),
		json.RawMessage(fmt.Sprintf(`{"update_id":2,"message":{"message_id":20,"from":{"id":%d},"chat":{"id":%d,"type":"private"},"voice":{"file_id":"x"}}}`, clientID, clientID)),
	}}
	e.cycle(e.runner())
	if len(e.ag.turns) != 1 || len(e.tg.sent) != 2 {
		t.Fatalf("turns=%d sent=%+v", len(e.ag.turns), e.tg.sent)
	}
}

func TestPermanentAgentFailureApologisesAndNotifiesAdmin(t *testing.T) {
	e := newEnv(t)
	e.ag.errs = []error{agent.ErrRefused}
	e.tg.batches = [][]json.RawMessage{{update(1, clientID, "private", "?")}}
	e.cycle(e.runner())
	if len(e.ag.turns) != 1 {
		t.Fatalf("permanent failure retried: %d turns", len(e.ag.turns))
	}
	if len(e.tg.sent) != 2 || e.tg.sent[0].Text != apology["client"] || e.tg.sent[1].ChatID != adminID {
		t.Fatalf("sent = %+v", e.tg.sent)
	}
	st, _, _, _ := e.s.Q().OutboxStatus(context.Background(), "agent:tg:1")
	if st != "dead" {
		t.Fatalf("agent job status = %s", st)
	}
}

func TestTransientAgentFailureRetriesThenRecovers(t *testing.T) {
	e := newEnv(t)
	e.ag.errs = []error{&anthropic.Error{StatusCode: 529}, errors.New("connection reset")}
	e.tg.batches = [][]json.RawMessage{{update(1, adminID, "private", "status?")}}
	r := e.runner()
	e.cycle(r)
	for range 3 {
		e.now = e.now.Add(time.Minute)
		e.drain(r)
	}
	if len(e.ag.turns) != 3 || len(e.tg.sent) != 1 || e.tg.sent[0].Text != "admin: status?" {
		t.Fatalf("turns=%d sent=%+v", len(e.ag.turns), e.tg.sent)
	}
}

func TestTransientAgentFailureGivesUpAfterThree(t *testing.T) {
	e := newEnv(t)
	for range 5 {
		e.ag.errs = append(e.ag.errs, &anthropic.Error{StatusCode: 500})
	}
	e.tg.batches = [][]json.RawMessage{{update(1, adminID, "private", "x")}}
	r := e.runner()
	e.cycle(r)
	for range 5 {
		e.now = e.now.Add(time.Hour)
		e.drain(r)
	}
	if len(e.ag.turns) != agentMaxAttempts {
		t.Fatalf("agent attempts = %d, want %d", len(e.ag.turns), agentMaxAttempts)
	}
	// Admin's own failure: apology to admin only, no extra admin note.
	if len(e.tg.sent) != 1 || e.tg.sent[0].Text != apology["admin"] {
		t.Fatalf("sent = %+v", e.tg.sent)
	}
}

func TestOldMessagesAreFoldedIntoSummary(t *testing.T) {
	e := newEnv(t)
	r := e.runner()
	r.HistoryMax, r.HistoryKeep = 4, 2
	for i := int64(1); i <= 3; i++ { // 3 turns → 6 messages, then a 7th inbound
		e.tg.batches = [][]json.RawMessage{{update(i, clientID, "private", fmt.Sprintf("m%d", i))}}
		e.cycle(r)
	}
	if len(e.ag.summaries) != 1 {
		t.Fatalf("summaries = %d, want 1", len(e.ag.summaries))
	}
	last := e.ag.turns[len(e.ag.turns)-1]
	if last.Summary != "summary of 3 messages" || len(last.History) != 2 {
		t.Fatalf("last turn summary=%q history=%+v", last.Summary, last.History)
	}
	// Next turn reuses the stored summary without re-summarizing.
	e.tg.batches = [][]json.RawMessage{{update(4, clientID, "private", "m4")}}
	e.cycle(r)
	if len(e.ag.summaries) != 1 || e.ag.turns[len(e.ag.turns)-1].Summary != "summary of 3 messages" {
		t.Fatalf("summary not reused: %d summaries", len(e.ag.summaries))
	}
}

func TestAgentRetryable(t *testing.T) {
	cases := map[error]bool{
		agent.ErrRefused:                         false,
		agent.ErrIterationCap:                    false,
		&anthropic.Error{StatusCode: 400}:        false,
		&anthropic.Error{StatusCode: 401}:        false,
		&anthropic.Error{StatusCode: 429}:        true,
		&anthropic.Error{StatusCode: 529}:        true,
		errors.New("dial tcp: i/o timeout"):      true,
		fmt.Errorf("wrap: %w", agent.ErrRefused): false,
	}
	for err, want := range cases {
		if got := agentRetryable(err); got != want {
			t.Errorf("agentRetryable(%v) = %v, want %v", err, got, want)
		}
	}
}

func TestStartGetsGreetingWithoutAgent(t *testing.T) {
	e := newEnv(t)
	e.tg.batches = [][]json.RawMessage{{update(1, clientID, "private", "/start"), update(2, adminID, "private", "/start")}}
	e.cycle(e.runner())
	if len(e.ag.turns) != 0 {
		t.Fatal("/start must not call the model")
	}
	if len(e.tg.sent) != 2 || e.tg.sent[0].Text != greeting["client"] || e.tg.sent[1].Text != greeting["admin"] {
		t.Fatalf("sent = %+v", e.tg.sent)
	}
}

func TestAdminNotesAreDelivered(t *testing.T) {
	e := newEnv(t)
	e.ag.notes = []string{`Wants customer phone on orders: "order me phone number dikhna chahiye"`}
	e.tg.batches = [][]json.RawMessage{{update(1, clientID, "private", "order me phone number dikhna chahiye")}}
	e.cycle(e.runner())
	if len(e.tg.sent) != 2 || e.tg.sent[0].ChatID != clientID || e.tg.sent[1].ChatID != adminID ||
		e.tg.sent[1].Text != "📝 From the client: "+`Wants customer phone on orders: "order me phone number dikhna chahiye"` {
		t.Fatalf("sent = %+v", e.tg.sent)
	}
}

// ---- voice ----

type fakeSTT struct {
	mu    sync.Mutex
	texts map[string]string // by clip contents
	err   error
	calls int
}

func (f *fakeSTT) Transcribe(_ context.Context, clip []byte, _ string) (speech.Transcript, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return speech.Transcript{}, f.err
	}
	return speech.Transcript{Text: f.texts[string(clip)], Lang: "hi-IN"}, nil
}

type fakeTTS struct {
	mu   sync.Mutex
	said []string
	err  error
}

func (f *fakeTTS) SynthesizeWAV(_ context.Context, text, lang string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	f.said = append(f.said, lang+"|"+text)
	return []byte("WAV"), nil
}
func (f *fakeTTS) MaxChars() int { return 2400 }

type fakeAudio struct{}

func (fakeAudio) SplitForSTT(_ context.Context, in []byte, _ time.Duration) ([][]byte, error) {
	return [][]byte{in}, nil
}
func (fakeAudio) WAVsToOggOpus(_ context.Context, wavs [][]byte) ([]byte, int, error) {
	return []byte("OggS"), 3, nil
}

func voiceUpdate(id, from int64, fileID string, secs int) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(
		`{"update_id":%d,"message":{"message_id":%d,"from":{"id":%d},"chat":{"id":%d,"type":"private"},"voice":{"file_id":%q,"duration":%d,"mime_type":"audio/ogg"}}}`,
		id, id*10, from, from, fileID, secs))
}

func (e *env) voiceRunner(stt *fakeSTT, tts *fakeTTS) *Runner {
	r := e.runner()
	r.Voice = &speech.Service{STT: stt, TTS: tts, Audio: fakeAudio{}}
	return r
}

func TestVoiceNoteGetsVoiceThenTextReply(t *testing.T) {
	e := newEnv(t)
	stt := &fakeSTT{texts: map[string]string{"OGG:v1": "sales report kaise nikale"}}
	tts := &fakeTTS{}
	e.ag.dev = "Reports में Sales Report खोलिए।"
	e.tg.batches = [][]json.RawMessage{{voiceUpdate(1, clientID, "v1", 6)}}
	e.cycle(e.voiceRunner(stt, tts))

	if len(e.ag.turns) != 1 || e.ag.turns[0].ReplyMode != "voice" {
		t.Fatalf("turns = %+v", e.ag.turns)
	}
	h := e.ag.turns[0].History
	if h[len(h)-1].Text != "(voice) sales report kaise nikale" {
		t.Fatalf("history = %+v", h)
	}
	if strings.Join(e.tg.order, ",") != "voice,text" {
		t.Fatalf("send order = %v, want voice then text", e.tg.order)
	}
	if len(tts.said) != 1 || tts.said[0] != "hi-IN|Reports में Sales Report खोलिए।" {
		t.Fatalf("spoke %q", tts.said)
	}
	if e.tg.sent[0].Text != "client: (voice) sales report kaise nikale" {
		t.Fatalf("text = %q", e.tg.sent[0].Text)
	}
	if n := e.count("messages"); n != 2 { // voice in (with transcript) + one text out; the voice bubble isn't logged twice
		t.Fatalf("messages = %d", n)
	}
	if len(e.tg.actions) == 0 {
		t.Fatal("no chat actions shown")
	}
}

func TestEchoTranscriptPrefixesText(t *testing.T) {
	e := newEnv(t)
	stt := &fakeSTT{texts: map[string]string{"OGG:v1": "order excel me GST chahiye"}}
	e.ag.echo, e.ag.dev = true, "ठीक है।"
	e.tg.batches = [][]json.RawMessage{{voiceUpdate(1, clientID, "v1", 6)}}
	e.cycle(e.voiceRunner(stt, &fakeTTS{}))
	if !strings.HasPrefix(e.tg.sent[0].Text, "Maine suna: “order excel me GST chahiye”\n\n") {
		t.Fatalf("text = %q", e.tg.sent[0].Text)
	}
}

func TestAdminVoiceRepliesInEnglishVoice(t *testing.T) {
	e := newEnv(t)
	stt := &fakeSTT{texts: map[string]string{"OGG:a": "how do I ship"}}
	tts := &fakeTTS{}
	e.tg.batches = [][]json.RawMessage{{voiceUpdate(1, adminID, "a", 3)}}
	e.cycle(e.voiceRunner(stt, tts))
	if len(tts.said) != 1 || tts.said[0] != "en-IN|admin: (voice) how do I ship" {
		t.Fatalf("spoke %q", tts.said)
	}
}

func TestSilentVoiceNoteAsksAgain(t *testing.T) {
	e := newEnv(t)
	e.tg.batches = [][]json.RawMessage{{voiceUpdate(1, clientID, "silent", 4)}}
	e.cycle(e.voiceRunner(&fakeSTT{texts: map[string]string{}}, &fakeTTS{}))
	if len(e.ag.turns) != 0 || len(e.tg.sent) != 1 || e.tg.sent[0].Text != notHeard["client"] {
		t.Fatalf("turns=%d sent=%+v", len(e.ag.turns), e.tg.sent)
	}
}

func TestSTTFailureApologisesAndNotifiesAdmin(t *testing.T) {
	e := newEnv(t)
	r := e.voiceRunner(&fakeSTT{err: errors.New("invalid audio")}, &fakeTTS{})
	r.VoiceRetryable = func(error) bool { return false }
	e.tg.batches = [][]json.RawMessage{{voiceUpdate(1, clientID, "v1", 4)}}
	e.cycle(r)
	if len(e.tg.sent) != 2 || e.tg.sent[0].Text != sttFailed["client"] || e.tg.sent[1].ChatID != adminID {
		t.Fatalf("sent = %+v", e.tg.sent)
	}
}

func TestTTSFailureStillSendsText(t *testing.T) {
	e := newEnv(t)
	r := e.voiceRunner(&fakeSTT{texts: map[string]string{"OGG:v1": "namaste"}}, &fakeTTS{err: errors.New("bad speaker")})
	r.VoiceRetryable = func(error) bool { return false }
	e.ag.dev = "नमस्ते।"
	e.tg.batches = [][]json.RawMessage{{voiceUpdate(1, clientID, "v1", 2)}}
	e.cycle(r)
	if len(e.tg.voices) != 0 || len(e.tg.sent) != 1 || e.tg.sent[0].Text != "client: (voice) namaste" {
		t.Fatalf("voices=%d sent=%+v", len(e.tg.voices), e.tg.sent)
	}
	if st, _, _, _ := e.s.Q().OutboxStatus(context.Background(), "voice:tg:1"); st != "dead" {
		t.Fatalf("voice job status = %s", st)
	}
}

func TestVoiceDisabledAndTooLong(t *testing.T) {
	e := newEnv(t)
	e.tg.batches = [][]json.RawMessage{{voiceUpdate(1, clientID, "v1", 5)}}
	e.cycle(e.runner()) // no speech provider configured
	if len(e.tg.sent) != 1 || e.tg.sent[0].Text != voiceOff["client"] {
		t.Fatalf("disabled: %+v", e.tg.sent)
	}
	e2 := newEnv(t)
	e2.tg.batches = [][]json.RawMessage{{voiceUpdate(1, clientID, "v1", 900)}}
	stt := &fakeSTT{}
	e2.cycle(e2.voiceRunner(stt, &fakeTTS{}))
	if stt.calls != 0 || len(e2.tg.sent) != 1 || e2.tg.sent[0].Text != tooLong["client"] {
		t.Fatalf("too long: calls=%d sent=%+v", stt.calls, e2.tg.sent)
	}
}

func TestTextThenVoiceBothAnswered(t *testing.T) {
	e := newEnv(t)
	stt := &fakeSTT{texts: map[string]string{"OGG:v1": "aur ek baat"}}
	e.ag.dev = "ठीक है।"
	e.tg.batches = [][]json.RawMessage{{update(1, clientID, "private", "pehla sawaal"), voiceUpdate(2, clientID, "v1", 3)}}
	e.cycle(e.voiceRunner(stt, &fakeTTS{}))
	if len(e.ag.turns) != 2 || e.ag.turns[0].ReplyMode != "text" || e.ag.turns[1].ReplyMode != "voice" {
		t.Fatalf("turns = %+v", e.ag.turns)
	}
}
