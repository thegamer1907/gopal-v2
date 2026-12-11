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
	"github.com/thegamer1907/gopal-v2/bot/internal/github"
	"github.com/thegamer1907/gopal-v2/bot/internal/lifecycle"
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

	files     map[string][]byte // DownloadFile contents by file_id (default "OGG:<id>")
	dlErrs    []error           // consumed one per DownloadFile call
	downloads int
	copies    []CopyJob
	buttons   []SendButtonsJob // SendButtons calls (Tokens unset)
	answered  []AnswerCallbackJob
	cleared   []ClearButtonsJob
	albums    []fakeAlbum
}

func (f *fakeTG) SendButtons(_ context.Context, chatID int64, text string, rows [][]telegram.Button) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.buttons = append(f.buttons, SendButtonsJob{ChatID: chatID, Text: text, Rows: rows})
	f.order = append(f.order, "buttons")
	return int64(5000 + len(f.buttons)), nil
}

func (f *fakeTG) AnswerCallback(_ context.Context, id, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answered = append(f.answered, AnswerCallbackJob{CallbackID: id, Text: text})
	return nil
}

func (f *fakeTG) ClearButtons(_ context.Context, chatID, messageID int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cleared = append(f.cleared, ClearButtonsJob{ChatID: chatID, MessageID: messageID})
	return nil
}

func (f *fakeTG) SendVoice(_ context.Context, chatID int64, ogg []byte, seconds int) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.voices = append(f.voices, SendText{ChatID: chatID, Text: string(ogg)})
	f.order = append(f.order, "voice")
	return 2000, nil
}

func (f *fakeTG) DownloadFile(_ context.Context, fileID string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.downloads++
	if len(f.dlErrs) > 0 {
		err := f.dlErrs[0]
		f.dlErrs = f.dlErrs[1:]
		return nil, err
	}
	if b, ok := f.files[fileID]; ok {
		return b, nil
	}
	return []byte("OGG:" + fileID), nil
}

func (f *fakeTG) CopyMessage(_ context.Context, chatID, fromChatID, messageID int64) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.copies = append(f.copies, CopyJob{ChatID: chatID, FromChatID: fromChatID, MessageID: messageID})
	return 3000, nil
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
	// tools are request-tool calls made on the next successful turn; their results
	// are recorded in toolOut.
	tools   []toolCall
	toolOut []string
}

type toolCall struct{ name, input string }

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
	for _, tc := range a.tools {
		out, isErr := t.Requests.RunRequestTool(context.Background(), tc.name, []byte(tc.input))
		if isErr {
			out = "ERR " + out
		}
		a.toolOut = append(a.toolOut, out)
	}
	a.tools = nil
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

// ---- photos and documents ----

const fakePNG = "\x89PNG\r\n\x1a\nfake-image-bytes"

func photoUpdate(id, from int64, fileID, caption string) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(
		`{"update_id":%d,"message":{"message_id":%d,"from":{"id":%d},"chat":{"id":%d,"type":"private"},"caption":%q,`+
			`"photo":[{"file_id":"%s-small","width":90,"height":60,"file_size":900},{"file_id":%q,"width":1280,"height":853,"file_size":90000}]}}`,
		id, id*10, from, from, caption, fileID, fileID))
}

func docUpdate(id, from int64, fileID, name, mime string, size int64) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(
		`{"update_id":%d,"message":{"message_id":%d,"from":{"id":%d},"chat":{"id":%d,"type":"private"},`+
			`"document":{"file_id":%q,"file_name":%q,"mime_type":%q,"file_size":%d}}}`,
		id, id*10, from, from, fileID, name, mime, size))
}

func (e *env) mediaRunner() *Runner {
	r := e.runner()
	r.MediaDir = e.t.TempDir()
	return r
}

// settle advances the clock past MediaSettle and runs what became due.
func (e *env) settle(r *Runner) {
	e.t.Helper()
	e.now = e.now.Add(5 * time.Second)
	e.drain(r)
}

func lastTurn(t *testing.T, ag *fakeAgent) agent.Turn {
	t.Helper()
	if len(ag.turns) == 0 {
		t.Fatal("no agent turn")
	}
	return ag.turns[len(ag.turns)-1]
}

func TestPhotoWithCaptionReachesAgentAsImage(t *testing.T) {
	e := newEnv(t)
	e.tg.files = map[string][]byte{"p1": []byte(fakePNG)}
	e.tg.batches = [][]json.RawMessage{{photoUpdate(1, clientID, "p1", "aisa format chahiye")}}
	r := e.mediaRunner()
	e.cycle(r)
	if len(e.ag.turns) != 0 {
		t.Fatal("turn must wait for MediaSettle")
	}
	e.settle(r)
	h := lastTurn(t, e.ag).History
	last := h[len(h)-1]
	if last.Text != "[photo] aisa format chahiye" || len(last.Attachments) != 1 {
		t.Fatalf("last = %q, %d attachments", last.Text, len(last.Attachments))
	}
	if a := last.Attachments[0]; a.Kind != "image" || a.Mime != "image/png" || string(a.Data) != fakePNG {
		t.Fatalf("attachment %+v", a.Kind)
	}
	if n := e.count("media"); n != 1 {
		t.Fatalf("media rows = %d", n)
	}
	if len(e.tg.sent) != 1 || e.tg.sent[0].Text != "client: [photo] aisa format chahiye" {
		t.Fatalf("sent %+v", e.tg.sent)
	}
}

func TestAlbumThenTextAnsweredOnce(t *testing.T) {
	e := newEnv(t)
	e.tg.files = map[string][]byte{"a": []byte(fakePNG + "a"), "b": []byte(fakePNG + "b")}
	e.tg.batches = [][]json.RawMessage{{
		photoUpdate(1, clientID, "a", ""), photoUpdate(2, clientID, "b", ""),
		update(3, clientID, "private", "ye dono bill dekho"),
	}}
	r := e.mediaRunner()
	e.cycle(r)
	e.settle(r)
	if len(e.ag.turns) != 1 {
		t.Fatalf("turns = %d, want 1", len(e.ag.turns))
	}
	h := e.ag.turns[0].History
	if len(h) != 3 || h[0].Text != "[photo]" || len(h[0].Attachments) != 1 || len(h[1].Attachments) != 1 || h[2].Text != "ye dono bill dekho" {
		t.Fatalf("history = %+v", h)
	}
	if len(e.tg.sent) != 1 {
		t.Fatalf("sent %d replies", len(e.tg.sent))
	}
}

func TestSamePhotoStoredOnce(t *testing.T) {
	e := newEnv(t)
	e.tg.files = map[string][]byte{"x": []byte(fakePNG), "y": []byte(fakePNG)}
	e.tg.batches = [][]json.RawMessage{{photoUpdate(1, clientID, "x", "one")}, {photoUpdate(2, clientID, "y", "again")}}
	r := e.mediaRunner()
	e.cycle(r)
	e.settle(r)
	e.cycle(r)
	e.settle(r)
	if n := e.count("media"); n != 1 {
		t.Fatalf("media rows = %d", n)
	}
	if len(e.ag.turns) != 2 || len(lastTurn(t, e.ag).History[2].Attachments) != 1 {
		t.Fatalf("turns = %d", len(e.ag.turns))
	}
}

func TestDocuments(t *testing.T) {
	e := newEnv(t)
	e.tg.files = map[string][]byte{"pdf": []byte("%PDF-1.4\n<< /Type /Page >>\n<< /Type /Page >>\n"), "csv": []byte("item,qty\nrice,4\n")}
	e.tg.batches = [][]json.RawMessage{{docUpdate(1, adminID, "pdf", "bill.pdf", "application/pdf", 100)}}
	r := e.mediaRunner()
	e.cycle(r)
	e.settle(r)
	last := lastTurn(t, e.ag).History[0]
	if last.Text != "[PDF 'bill.pdf', 2 pages]" || last.Attachments[0].Kind != "pdf" || last.Attachments[0].Title != "bill.pdf" {
		t.Fatalf("pdf: %q %+v", last.Text, last.Attachments)
	}

	e.tg.batches = [][]json.RawMessage{{docUpdate(2, adminID, "csv", "stock.csv", "text/csv", 20)}}
	e.cycle(r)
	e.settle(r)
	h := lastTurn(t, e.ag).History
	last = h[len(h)-1]
	if last.Text != "[text file 'stock.csv']" || last.Attachments[0].Kind != "text" || string(last.Attachments[0].Data) != "item,qty\nrice,4" {
		t.Fatalf("csv: %q %+v", last.Text, last.Attachments)
	}
}

func TestUnsupportedAndTooBigDocuments(t *testing.T) {
	e := newEnv(t)
	e.tg.batches = [][]json.RawMessage{{docUpdate(1, clientID, "w", "rates.docx",
		"application/vnd.openxmlformats-officedocument.wordprocessingml.document", 5000)}}
	r := e.mediaRunner()
	e.cycle(r)
	if e.tg.downloads != 0 || len(e.ag.turns) != 1 {
		t.Fatalf("downloads=%d turns=%d", e.tg.downloads, len(e.ag.turns))
	}
	if got := e.ag.turns[0].History[0].Text; got != "[sent a Word file 'rates.docx' the bot can't open]" {
		t.Fatalf("label %q", got)
	}

	e.tg.batches = [][]json.RawMessage{{docUpdate(2, clientID, "big", "scan.pdf", "application/pdf", telegram.MaxDownload+1)}}
	e.cycle(r)
	if e.tg.downloads != 0 || len(e.ag.turns) != 1 || e.tg.sent[len(e.tg.sent)-1].Text != tooBig["client"] {
		t.Fatalf("too big: downloads=%d turns=%d sent=%+v", e.tg.downloads, len(e.ag.turns), e.tg.sent)
	}
}

func TestUnreadableAndUndownloadablePhotos(t *testing.T) {
	e := newEnv(t)
	// A document claiming to be a PDF that isn't one: the agent is told it couldn't be opened.
	e.tg.files = map[string][]byte{"bad": []byte("not a pdf")}
	e.tg.batches = [][]json.RawMessage{{docUpdate(1, clientID, "bad", "x.pdf", "application/pdf", 9)}}
	r := e.mediaRunner()
	e.cycle(r)
	e.settle(r)
	if got := lastTurn(t, e.ag).History[0].Text; got != "[PDF 'x.pdf' couldn't be opened]" {
		t.Fatalf("label %q", got)
	}

	// Download keeps failing: after the last attempt the agent still answers.
	e.tg.dlErrs = []error{errors.New("net down"), errors.New("net down"), errors.New("net down"), errors.New("net down")}
	e.tg.batches = [][]json.RawMessage{{photoUpdate(2, clientID, "p", "")}}
	e.cycle(r)
	for range 5 {
		e.now = e.now.Add(time.Minute)
		e.drain(r)
	}
	h := lastTurn(t, e.ag).History
	if got := h[len(h)-1].Text; got != "[photo couldn't be opened]" {
		t.Fatalf("label %q", got)
	}
}

func TestLatePhotoStillAnswered(t *testing.T) {
	e := newEnv(t)
	e.tg.files = map[string][]byte{"p": []byte(fakePNG)}
	e.tg.dlErrs = []error{errors.New("blip")}
	e.tg.batches = [][]json.RawMessage{{photoUpdate(1, clientID, "p", ""), update(2, clientID, "private", "kya hua")}}
	r := e.mediaRunner()
	e.cycle(r) // photo download fails once; the text is answered without it
	if len(e.ag.turns) != 1 || e.ag.turns[0].History[0].Text != "[photo, still loading: not visible yet]" {
		t.Fatalf("turns %+v", e.ag.turns)
	}
	e.now = e.now.Add(time.Minute)
	e.drain(r) // download succeeds → forced turn
	e.settle(r)
	if len(e.ag.turns) != 2 || len(e.ag.turns[1].History[0].Attachments) != 1 {
		t.Fatalf("late photo not answered: %d turns", len(e.ag.turns))
	}
}

func TestOldPhotosAreOnlyDescribed(t *testing.T) {
	e := newEnv(t)
	e.tg.files = map[string][]byte{"p": []byte(fakePNG)}
	e.tg.batches = [][]json.RawMessage{{photoUpdate(1, clientID, "p", "bill")}}
	r := e.mediaRunner()
	e.cycle(r)
	e.settle(r)
	e.now = e.now.Add(3 * time.Hour)
	e.tg.batches = [][]json.RawMessage{{update(2, clientID, "private", "aur?")}}
	e.cycle(r)
	h := lastTurn(t, e.ag).History
	if h[0].Text != "[earlier photo, no longer attached] bill" || len(h[0].Attachments) != 0 {
		t.Fatalf("old photo: %q, %d attachments", h[0].Text, len(h[0].Attachments))
	}
}

func TestNoteToAdminCarriesThePhotoOnce(t *testing.T) {
	e := newEnv(t)
	e.tg.files = map[string][]byte{"p": []byte(fakePNG)}
	e.ag.notes = []string{"Wants a bill format like the photo"}
	e.tg.batches = [][]json.RawMessage{{photoUpdate(1, clientID, "p", "aisa bill chahiye")}}
	r := e.mediaRunner()
	e.cycle(r)
	e.settle(r)
	if len(e.tg.copies) != 1 || e.tg.copies[0] != (CopyJob{ChatID: adminID, FromChatID: clientID, MessageID: 10}) {
		t.Fatalf("copies %+v", e.tg.copies)
	}
	// A later note in the same burst doesn't copy it again.
	e.ag.notes = []string{"He is waiting"}
	e.tg.batches = [][]json.RawMessage{{update(2, clientID, "private", "kab tak?")}}
	e.cycle(r)
	if len(e.tg.copies) != 1 {
		t.Fatalf("copied again: %+v", e.tg.copies)
	}
}

func TestMediaOffGetsFixedReply(t *testing.T) {
	e := newEnv(t)
	e.tg.batches = [][]json.RawMessage{{photoUpdate(1, clientID, "p", "")}}
	e.cycle(e.runner()) // no MediaDir
	if len(e.ag.turns) != 0 || len(e.tg.sent) != 1 || e.tg.sent[0].Text != notYet["client"] {
		t.Fatalf("turns=%d sent=%+v", len(e.ag.turns), e.tg.sent)
	}
}

// ---- change requests (M5) ----

type fakeIssues struct {
	build   *fakeBuild // M6 state, see fakegh_test.go
	created [][]string // labels passed to each CreateIssue
	mu      sync.Mutex
	issues  []github.Issue
	labels  map[int64][]string
	ensured []string
	creates int
	err     error
}

func (f *fakeIssues) EnsureLabel(_ context.Context, l github.Label) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensured = append(f.ensured, l.Name)
	return f.err
}

func (f *fakeIssues) FindIssue(_ context.Context, label, marker string) (github.Issue, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, is := range f.issues {
		if strings.Contains(is.Body, marker) {
			return is, true, nil
		}
	}
	return github.Issue{}, false, f.err
}

func (f *fakeIssues) CreateIssue(_ context.Context, title, body string, labels []string) (github.Issue, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return github.Issue{}, f.err
	}
	f.creates++
	is := github.Issue{Number: int64(100 + len(f.issues)), URL: fmt.Sprintf("https://github.com/o/r/issues/%d", 100+len(f.issues)), Body: "# " + title + "\n" + body}
	for _, l := range labels {
		is.Labels = append(is.Labels, struct {
			Name string `json:"name"`
		}{l})
	}
	f.created = append(f.created, labels)
	f.issues = append(f.issues, is)
	return is, nil
}

func (f *fakeIssues) AddLabels(_ context.Context, n int64, labels ...string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.labels == nil {
		f.labels = map[int64][]string{}
	}
	f.labels[n] = append(f.labels[n], labels...)
	return nil
}

const fullSpec = `{"change_number":0,"title":"Bold total row on Sales Report","problem":"Total is hard to see","desired_behavior":"Show the total row in bold",` +
	`"acceptance_criteria":["Sales Report's total row is bold"],"out_of_scope":[],"client_quotes":["total wali line mota karo"],"photo_notes":""}`

func callbackUpdate(id, from int64, chatID, msgID int64, data string) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(
		`{"update_id":%d,"callback_query":{"id":"cb%d","from":{"id":%d},"message":{"message_id":%d,"chat":{"id":%d,"type":"private"}},"data":%q}}`,
		id, id, from, msgID, chatID, data))
}

// buttonData finds a button's callback data by its label prefix in the last keyboard sent.
func (e *env) buttonData(label string) string {
	e.t.Helper()
	if len(e.tg.buttons) == 0 {
		e.t.Fatal("no buttons sent")
	}
	for _, row := range e.tg.buttons[len(e.tg.buttons)-1].Rows {
		for _, b := range row {
			if strings.HasPrefix(b.Text, label) {
				return b.Data
			}
		}
	}
	e.t.Fatalf("no %q button", label)
	return ""
}

func (e *env) requestRunner(gh GitHubAPI) *Runner {
	r := e.runner()
	if gh != nil {
		r.GitHub = gh
	}
	r.AppLogin = appLogin
	return r
}

func (e *env) sentTo(chat int64) []string {
	var out []string
	for _, s := range e.tg.sent {
		if s.ChatID == chat {
			out = append(out, s.Text)
		}
	}
	return out
}

// proposeAsClient runs a client turn in which the agent drafts and proposes.
func (e *env) proposeAsClient(r *Runner, updateID int64, text string) {
	e.t.Helper()
	e.ag.tools = []toolCall{{"draft_spec", fullSpec}, {"propose_spec_for_confirmation", `{"readback":"Sales Report me total wali line bold ho jayegi.","readback_devanagari":""}`}}
	e.tg.batches = [][]json.RawMessage{{update(updateID, clientID, "private", text)}}
	e.cycle(r)
}

func TestRequestReadbackTapCreatesIssue(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{}
	r := e.requestRunner(gh)
	e.proposeAsClient(r, 1, "total wali line mota karo")

	if !strings.HasPrefix(e.ag.toolOut[0], "Saved request #1, spec v1") || !strings.HasPrefix(e.ag.toolOut[1], "Request #1 v1 will be read back") {
		t.Fatalf("tool results %q", e.ag.toolOut)
	}
	// One message: the reply line, then the read-back, with buttons.
	if len(e.tg.buttons) != 1 || e.tg.buttons[0].ChatID != clientID ||
		e.tg.buttons[0].Text != "client: total wali line mota karo\n\nSales Report me total wali line bold ho jayegi." {
		t.Fatalf("buttons %+v", e.tg.buttons)
	}
	if got := e.sentTo(adminID); len(got) != 1 || !strings.HasPrefix(got[0], "📝 The client started request #1") {
		t.Fatalf("admin got %q", got)
	}
	if !strings.Contains(e.ag.turns[0].RequestsContext, "No open requests") {
		t.Fatalf("context before: %q", e.ag.turns[0].RequestsContext)
	}

	// ✅ tap.
	e.tg.batches = [][]json.RawMessage{{callbackUpdate(2, clientID, clientID, 5001, e.buttonData("✅"))}}
	e.cycle(r)
	req, _ := e.s.Q().RequestByID(context.Background(), 1)
	if req.State != "planning" || req.IssueNumber != 100 || req.IssueURL == "" {
		t.Fatalf("request %+v", req)
	}
	if gh.creates != 1 || !strings.Contains(gh.issues[0].Body, "<!-- gopal-bot:db="+e.instance()+" request=1 spec=1 -->") ||
		len(gh.created) != 1 || strings.Join(gh.created[0], ",") != "from-client,ready-for-claude" || len(gh.labels[100]) != 0 ||
		strings.Join(gh.ensured, ",") != "from-client,ready-for-claude" {
		t.Fatalf("github %+v labels %v ensured %v", gh.issues, gh.labels, gh.ensured)
	}
	if len(e.tg.answered) != 1 || len(e.tg.cleared) != 1 || e.tg.cleared[0].MessageID != 5001 {
		t.Fatalf("answered %v cleared %v", e.tg.answered, e.tg.cleared)
	}
	if got := e.sentTo(clientID); got[len(got)-1] != tapReplies["client"]["planning"] {
		t.Fatalf("client got %q", got)
	}
	admin := e.sentTo(adminID)
	if len(admin) != 3 || !strings.HasPrefix(admin[1], "✅ The client confirmed request #1") || !strings.HasPrefix(admin[2], "🔗 Issue #100 for request #1") {
		t.Fatalf("admin got %q", admin)
	}

	// Tapping again (or any button of that read-back): stale toast, nothing else happens.
	e.tg.batches = [][]json.RawMessage{{callbackUpdate(3, clientID, clientID, 5001, e.buttonData("❌"))}}
	e.cycle(r)
	if gh.creates != 1 || e.tg.answered[1].Text != tapReplies["client"]["stale"] {
		t.Fatalf("stale tap: creates=%d answered=%v", gh.creates, e.tg.answered)
	}
	// The tap is in the conversation for the agent.
	e.tg.batches = [][]json.RawMessage{{update(4, clientID, "private", "kya hua?")}}
	e.cycle(r)
	turn := lastTurn(t, e.ag)
	if !strings.Contains(turn.RequestsContext, `#1 "Bold total row on Sales Report" (the client's): Claude is planning it (before building)`) {
		t.Fatalf("context: %q", turn.RequestsContext)
	}
	found := false
	for _, h := range turn.History {
		found = found || h.Text == "[tapped ✅ confirm on request #1]"
	}
	if !found {
		t.Fatalf("tap missing from history: %+v", turn.History)
	}
}

func TestChangeTapAndOutdatedButtons(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{}
	r := e.requestRunner(gh)
	e.proposeAsClient(r, 1, "total bold karo")
	ok := e.buttonData("✅")
	e.tg.batches = [][]json.RawMessage{{callbackUpdate(2, clientID, clientID, 5001, e.buttonData("✏️"))}}
	e.cycle(r)
	if req, _ := e.s.Q().RequestByID(context.Background(), 1); req.State != "draft" {
		t.Fatalf("state %s", req.State)
	}
	if got := e.sentTo(clientID); got[len(got)-1] != tapReplies["client"]["spec_change"] {
		t.Fatalf("client got %q", got)
	}
	// The ✅ of that read-back no longer works.
	e.tg.batches = [][]json.RawMessage{{callbackUpdate(3, clientID, clientID, 5001, ok)}}
	e.cycle(r)
	if gh.creates != 0 || e.tg.answered[len(e.tg.answered)-1].Text != tapReplies["client"]["stale"] {
		t.Fatal("outdated ✅ worked")
	}
}

func TestQueueThenDoneStartsNext(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{}
	r := e.requestRunner(gh)
	e.proposeAsClient(r, 1, "pehla kaam")
	e.tg.batches = [][]json.RawMessage{{callbackUpdate(2, clientID, clientID, 5001, e.buttonData("✅"))}}
	e.cycle(r)
	// The admin proposes their own request and confirms it: it queues.
	e.ag.tools = []toolCall{{"draft_spec", strings.Replace(fullSpec, "Bold total row", "Admin tweak", 1)}, {"propose_spec_for_confirmation", `{"readback":"Admin tweak.","readback_devanagari":""}`}}
	e.tg.batches = [][]json.RawMessage{{update(3, adminID, "private", "please add X")}}
	e.cycle(r)
	if e.tg.buttons[1].Rows[0][0].Text != "✅ Build it now" {
		t.Fatalf("admin buttons %+v", e.tg.buttons[1].Rows)
	}
	e.tg.batches = [][]json.RawMessage{{callbackUpdate(4, adminID, adminID, 5002, e.buttonData("✅"))}}
	e.cycle(r)
	if req, _ := e.s.Q().RequestByID(context.Background(), 2); req.State != "queued" || gh.creates != 1 {
		t.Fatalf("second request %+v creates %d", req, gh.creates)
	}
	// /done on #1 → #2 starts and gets its issue.
	e.tg.batches = [][]json.RawMessage{{update(5, adminID, "private", "/done 1")}}
	e.cycle(r)
	req2, _ := e.s.Q().RequestByID(context.Background(), 2)
	if req2.State != "planning" || req2.IssueNumber != 101 || gh.creates != 2 {
		t.Fatalf("after /done: %+v creates %d", req2, gh.creates)
	}
	admin := e.sentTo(adminID)
	if !slicesContain(admin, "Request #1 is now released. Starting #2 \"Admin tweak on Sales Report\" next.") {
		t.Fatalf("admin got %q", admin)
	}
	// /requests lists what's open.
	e.tg.batches = [][]json.RawMessage{{update(6, adminID, "private", "/requests")}}
	e.cycle(r)
	if got := e.sentTo(adminID); !strings.HasPrefix(got[len(got)-1], "#2 planning: Admin tweak on Sales Report (spec v1)\n   https://github.com/o/r/issues/101") {
		t.Fatalf("/requests: %q", got[len(got)-1])
	}
	if len(e.ag.turns) != 2 {
		t.Fatalf("admin commands must not reach the agent: %d turns", len(e.ag.turns))
	}
}

// instance is the test database's instance ID (migration 14).
func (e *env) instance() string {
	e.t.Helper()
	id, err := e.s.Q().InstanceID(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	return id
}

func slicesContain(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func TestIssueCreationIsIdempotent(t *testing.T) {
	e := newEnv(t)
	// The issue was created before a crash, but its number was never recorded.
	gh := &fakeIssues{issues: []github.Issue{{Number: 42, URL: "u42", Body: "x\n<!-- gopal-bot:db=" + e.instance() + " request=1 spec=1 -->"}}}
	r := e.requestRunner(gh)
	e.proposeAsClient(r, 1, "kaam")
	e.tg.batches = [][]json.RawMessage{{callbackUpdate(2, clientID, clientID, 5001, e.buttonData("✅"))}}
	e.cycle(r)
	req, _ := e.s.Q().RequestByID(context.Background(), 1)
	if gh.creates != 0 || req.IssueNumber != 42 || strings.Join(gh.labels[42], ",") != "ready-for-claude" {
		t.Fatalf("creates=%d req=%+v labels=%v", gh.creates, req, gh.labels)
	}
}

// Request numbers restart at 1 in every database. Prod's first request must not take over
// an issue another bot (the Mac dev bot) made for its own request #1, whether that issue
// has the old marker without a database ID or another database's ID (2026-12-09: prod's
// request #1 reported dev's closed issue #1 and merged PR #2 as its own).
func TestIssueFromAnotherDatabaseIsNotReused(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{issues: []github.Issue{
		{Number: 1, URL: "u1", Body: "old\n<!-- gopal-bot:request=1 spec=1 -->"},
		{Number: 9, URL: "u9", Body: "dev\n<!-- gopal-bot:db=0123456789ab request=1 spec=1 -->"},
	}}
	r := e.requestRunner(gh)
	e.proposeAsClient(r, 1, "kaam")
	e.tg.batches = [][]json.RawMessage{{callbackUpdate(2, clientID, clientID, 5001, e.buttonData("✅"))}}
	e.cycle(r)
	req, _ := e.s.Q().RequestByID(context.Background(), 1)
	if gh.creates != 1 || req.IssueNumber == 1 || req.IssueNumber == 9 || req.IssueNumber == 0 {
		t.Fatalf("creates=%d issue=%d: must create its own issue", gh.creates, req.IssueNumber)
	}
}

func TestIssueWithoutGitHubGoesToAdmin(t *testing.T) {
	e := newEnv(t)
	r := e.requestRunner(nil)
	e.proposeAsClient(r, 1, "kaam")
	e.tg.batches = [][]json.RawMessage{{callbackUpdate(2, clientID, clientID, 5001, e.buttonData("✅"))}}
	e.cycle(r)
	admin := e.sentTo(adminID)
	last := admin[len(admin)-1]
	if !strings.HasPrefix(last, "⚠️ GitHub isn't configured") || !strings.Contains(last, "Show the total row in bold") {
		t.Fatalf("admin got %q", last)
	}
}

func TestCancelRequestAndStrangerTap(t *testing.T) {
	e := newEnv(t)
	r := e.requestRunner(&fakeIssues{})
	e.proposeAsClient(r, 1, "kaam")
	// A stranger replaying the token does nothing.
	data := e.buttonData("✅")
	e.tg.batches = [][]json.RawMessage{{callbackUpdate(2, strangerID, strangerID, 5001, data)}}
	e.cycle(r)
	if req, _ := e.s.Q().RequestByID(context.Background(), 1); req.State != "spec_pending_ok" || len(e.tg.answered) != 0 {
		t.Fatalf("stranger tap: %+v", req)
	}
	e.ag.tools = []toolCall{{"cancel_request", `{"request_id":1}`}}
	e.tg.batches = [][]json.RawMessage{{update(3, clientID, "private", "rehne do ye")}}
	e.cycle(r)
	if e.tg.buttons[len(e.tg.buttons)-1].Text != "Request #1 band karein? (Bold total row on Sales Report)" {
		t.Fatalf("cancel ask %+v", e.tg.buttons)
	}
	e.tg.batches = [][]json.RawMessage{{callbackUpdate(4, clientID, clientID, 5002, e.buttonData("Haan"))}}
	e.cycle(r)
	if req, _ := e.s.Q().RequestByID(context.Background(), 1); req.State != "cancelled" {
		t.Fatalf("state %s", req.State)
	}
	if got := e.sentTo(adminID); !strings.HasPrefix(got[len(got)-1], "❌ The client dropped request #1") {
		t.Fatalf("admin got %q", got)
	}
}

func TestVoiceProposalNeedsDevanagariAndIsSpoken(t *testing.T) {
	e := newEnv(t)
	stt := &fakeSTT{texts: map[string]string{"OGG:v": "total bold karo"}}
	tts := &fakeTTS{}
	r := e.voiceRunner(stt, tts)
	e.ag.dev = "ठीक है।"
	e.ag.tools = []toolCall{{"draft_spec", fullSpec},
		{"propose_spec_for_confirmation", `{"readback":"Total bold hoga.","readback_devanagari":""}`},
		{"propose_spec_for_confirmation", `{"readback":"Total bold hoga.","readback_devanagari":"टोटल बोल्ड होगा।"}`}}
	e.tg.batches = [][]json.RawMessage{{voiceUpdate(1, clientID, "v", 4)}}
	e.cycle(r)
	if !strings.HasPrefix(e.ag.toolOut[1], "ERR Not done: reply mode is voice") {
		t.Fatalf("tool out %q", e.ag.toolOut)
	}
	if len(tts.said) != 1 || tts.said[0] != "hi-IN|ठीक है। टोटल बोल्ड होगा।" {
		t.Fatalf("spoke %q", tts.said)
	}
	if strings.Join(e.tg.order, ",") != "voice,buttons,text" { // voice, read-back with buttons, admin note
		t.Fatalf("order %v", e.tg.order)
	}
}

func TestIssueBodyGolden(t *testing.T) {
	got := IssueBody("a1b2c3d4e5f6", 12, 3, "the client", lifecycle.Spec{Changes: []lifecycle.Change{{
		Title: "T", Problem: "Total is hard to read", DesiredBehavior: "Bold total row",
		AcceptanceCriteria: []string{"Total row is bold", "Other rows unchanged"}, OutOfScope: []string{"PDF export"},
		ClientQuotes: []string{"total mota karo", "baaki same"}, PhotoNotes: "A paper bill with the total in a box.",
	}}})
	want := `## Request #12 (from the client via gopal-bot, spec v3)

**Problem:** Total is hard to read

**What it should do:** Bold total row

### Acceptance criteria
- [ ] Total row is bold
- [ ] Other rows unchanged

### Out of scope
- PDF export

### The client's words (as received; voice notes are speech-to-text and may contain mistakes)
> total mota karo
>
> baaki same

### From the photos sent (described in words; photos aren't uploaded because this repo is public)
A paper bill with the total in a box.

<!-- gopal-bot:db=a1b2c3d4e5f6 request=12 spec=3 -->
`
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

// Bundled request end to end: read-back → ➕ → a second, unrelated change → read-back
// of both → ✅ → one issue with both changes.
func TestBundleMoreTapAddsSecondChange(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{}
	r := e.requestRunner(gh)
	e.proposeAsClient(r, 1, "total wali line mota karo")
	if !strings.Contains(e.ag.toolOut[0], "1 of at most 5 changes: 1. Bold total row on Sales Report") ||
		!strings.Contains(e.ag.toolOut[1], "and ➕ (add another change)") {
		t.Fatalf("tool results %q", e.ag.toolOut)
	}
	rows := e.tg.buttons[0].Rows
	if len(rows) != 2 || len(rows[0]) != 2 || rows[0][0].Text != "✅ Bas, ab banao" || rows[0][1].Text != "➕ Aur kuch hai" ||
		rows[1][0].Text != "✏️ Badlav" || rows[1][1].Text != "❌ Rehne do" {
		t.Fatalf("buttons %+v", rows)
	}

	// ➕: back to draft, asked what else, the old ✅ stops working.
	oldOK := e.buttonData("✅")
	e.tg.batches = [][]json.RawMessage{{callbackUpdate(2, clientID, clientID, 5001, e.buttonData("➕"))}}
	e.cycle(r)
	if req, _ := e.s.Q().RequestByID(context.Background(), 1); req.State != "draft" {
		t.Fatalf("state %s", req.State)
	}
	if got := e.sentTo(clientID); got[len(got)-1] != tapReplies["client"]["spec_more"] {
		t.Fatalf("client got %q", got)
	}
	e.tg.batches = [][]json.RawMessage{{callbackUpdate(3, clientID, clientID, 5001, oldOK)}}
	e.cycle(r)
	if gh.creates != 0 {
		t.Fatal("stale ✅ created an issue")
	}

	// The next wish is added as change 2 and both are read back.
	second := `{"change_number":0,"title":"Wider Item column on Add Order","problem":"","desired_behavior":"Make the Item column wider",` +
		`"acceptance_criteria":["Long item names fit on Add Order"],"out_of_scope":[],"client_quotes":["item wala column bada karo"],"photo_notes":""}`
	e.ag.tools = []toolCall{{"draft_spec", second}, {"propose_spec_for_confirmation", `{"readback":"1. Total line bold\n2. Item column chauda","readback_devanagari":""}`}}
	e.tg.batches = [][]json.RawMessage{{update(4, clientID, "private", "item wala column bada karo")}}
	e.cycle(r)
	turn := lastTurn(t, e.ag)
	if !strings.Contains(turn.RequestsContext, "spec v1, 1 of at most 5 changes:\n  - change 1: {\"title\":\"Bold total row on Sales Report\"") {
		t.Fatalf("context: %q", turn.RequestsContext)
	}
	tapped := false
	for _, h := range turn.History {
		tapped = tapped || h.Text == "[tapped ➕ add another change on request #1]"
	}
	if !tapped {
		t.Fatalf("➕ tap missing from history: %+v", turn.History)
	}
	req, _ := e.s.Q().RequestByID(context.Background(), 1)
	if req.State != "spec_pending_ok" || req.SpecVersion != 2 || req.Title != "Bold total row on Sales Report (+1 more)" {
		t.Fatalf("request %+v", req)
	}

	e.tg.batches = [][]json.RawMessage{{callbackUpdate(5, clientID, clientID, 5002, e.buttonData("✅"))}}
	e.cycle(r)
	if gh.creates != 1 {
		t.Fatalf("creates %d", gh.creates)
	}
	body := gh.issues[0].Body
	for _, want := range []string{"# [bot] Bold total row on Sales Report (+1 more)\n", "This request bundles 2 changes.",
		"### Change 1: Bold total row on Sales Report", "### Change 2: Wider Item column on Add Order",
		"- [ ] Long item names fit on Add Order", "> item wala column bada karo", "<!-- gopal-bot:db=" + e.instance() + " request=1 spec=2 -->"} {
		if !strings.Contains(body, want) {
			t.Fatalf("issue body lacks %q:\n%s", want, body)
		}
	}
}

// A full request (5 changes) is read back without ➕.
func TestReadbackRowsWithoutMore(t *testing.T) {
	rows := readbackRows("admin", lifecycle.Buttons{"spec_ok": "a", "spec_change": "b", "cancel_ok": "c"})
	if len(rows[0]) != 1 || rows[0][0].Text != "✅ Build it now" || rows[1][0].Data != "t:b" {
		t.Fatalf("%+v", rows)
	}
}

func TestIssueBodyGoldenBundle(t *testing.T) {
	got := IssueBody("a1b2c3d4e5f6", 7, 4, "the client", lifecycle.Spec{Changes: []lifecycle.Change{
		{Title: "Bold total", DesiredBehavior: "Bold total row", AcceptanceCriteria: []string{"Total row is bold"}, ClientQuotes: []string{"mota karo"}},
		{Title: "Wider Item column", Problem: "Names are cut off", DesiredBehavior: "Wider Item column on Add Order",
			AcceptanceCriteria: []string{"Long names fit"}, OutOfScope: []string{"Other screens"}, PhotoNotes: "A screenshot of Add Order."},
	}})
	want := `## Request #7 (from the client via gopal-bot, spec v4)

This request bundles 2 changes. Build all of them in this one pull request, with one demo script that shows each of them.

### Change 1: Bold total

**What it should do:** Bold total row

#### Acceptance criteria
- [ ] Total row is bold

#### The client's words (as received; voice notes are speech-to-text and may contain mistakes)
> mota karo

### Change 2: Wider Item column

**Problem:** Names are cut off

**What it should do:** Wider Item column on Add Order

#### Acceptance criteria
- [ ] Long names fit

#### Out of scope
- Other screens

#### From the photos sent (described in words; photos aren't uploaded because this repo is public)
A screenshot of Add Order.

<!-- gopal-bot:db=a1b2c3d4e5f6 request=7 spec=4 -->
`
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

// Webhook mode (M8): an update Telegram posts goes through the same inbox as a polled
// one, a redelivery is handled once, and Run never calls getUpdates.
func TestAcceptUpdateWebhookMode(t *testing.T) {
	e := newEnv(t)
	r := e.runner()
	r.NoPolling = true
	ctx := context.Background()
	upd := update(1, clientID, "private", "namaste")
	for range 2 { // Telegram retried: stored once
		if err := r.AcceptUpdate(ctx, upd); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.AcceptUpdate(ctx, json.RawMessage(`{"no_update_id":true}`)); err != nil {
		t.Fatalf("undecodable update must be dropped, not retried: %v", err)
	}
	if n, _ := e.s.Q().Count(ctx, "inbox"); n != 1 {
		t.Fatalf("inbox rows %d", n)
	}
	if err := r.ProcessInbox(ctx); err != nil {
		t.Fatal(err)
	}
	e.drain(r)
	if got := e.sentTo(clientID); len(got) != 1 {
		t.Fatalf("client got %q", got)
	}

	rc, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	r.Run(rc)
	if len(e.tg.offsets) != 0 {
		t.Fatalf("getUpdates called %d times in webhook mode", len(e.tg.offsets))
	}
}
