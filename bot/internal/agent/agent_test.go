package agent

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/thegamer1907/gopal-v2/bot/internal/appdocs"
)

// fakeLLM replays scripted API responses (raw JSON, as the API returns them) and
// records every request as JSON.
type fakeLLM struct {
	responses []string
	requests  []map[string]any
	err       error
}

func (f *fakeLLM) New(_ context.Context, p anthropic.BetaMessageNewParams) (*anthropic.BetaMessage, error) {
	b, _ := json.Marshal(p)
	var m map[string]any
	json.Unmarshal(b, &m)
	f.requests = append(f.requests, m)
	if f.err != nil {
		return nil, f.err
	}
	if len(f.responses) == 0 {
		return nil, errors.New("fake: no more responses")
	}
	var msg anthropic.BetaMessage
	if err := json.Unmarshal([]byte(f.responses[0]), &msg); err != nil {
		return nil, err
	}
	f.responses = f.responses[1:]
	return &msg, nil
}

func msg(stop string, content ...string) string {
	return fmt.Sprintf(`{"id":"msg_%d","type":"message","role":"assistant","model":"claude-sonnet-5-5","stop_reason":%q,
		"content":[%s],"usage":{"input_tokens":100,"output_tokens":20,"cache_read_input_tokens":5000,"cache_creation_input_tokens":0}}`,
		time.Now().UnixNano(), stop, strings.Join(content, ","))
}

func toolUse(id, name, input string) string {
	return fmt.Sprintf(`{"type":"tool_use","id":%q,"name":%q,"input":%s}`, id, name, input)
}

func text(s string) string { return fmt.Sprintf(`{"type":"text","text":%q}`, s) }

func reply(t string) string {
	b, _ := json.Marshal(map[string]any{"text": t, "devanagari": "", "echo_transcript": false})
	return toolUse("tu_reply", "reply", string(b))
}

func testIndex(t *testing.T) *appdocs.Index {
	t.Helper()
	files := map[string]string{
		"docs/FEATURES.md": "# Features\n- Add Purchase Bill shows a Final Rate column\n",
		"docs/UI.md":       "# UI\n### Add Purchase Bill\nThe Final Rate column is the rate after GST.\n",
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for n, b := range files {
		tw.WriteHeader(&tar.Header{Name: "r-main/" + n, Mode: 0o644, Size: int64(len(b)), Typeflag: tar.TypeReg})
		tw.Write([]byte(b))
	}
	tw.Close()
	gz.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(buf.Bytes()) }))
	defer srv.Close()
	idx, err := appdocs.Fetch(context.Background(), srv.Client(), srv.URL, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return idx
}

func newAgent(t *testing.T, llm LLM) *Agent {
	idx := testIndex(t)
	return &Agent{LLM: llm, Docs: func() *appdocs.Index { return idx }, Model: "claude-sonnet-5-5", MaxIterations: 4,
		Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func turn(role, userText string) Turn {
	return Turn{UserRole: role, Now: time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC), History: []HistMsg{
		{Role: "user", Text: "namaste"}, {Role: "assistant", Text: "Namaste! Bataiye."}, {Role: "user", Text: userText},
	}}
}

func TestToolLoopThenReply(t *testing.T) {
	llm := &fakeLLM{responses: []string{
		msg("tool_use", text("Let me check."), toolUse("tu_1", "search_app_docs", `{"query":"Final Rate","scope":"docs"}`)),
		msg("tool_use", reply("Add Purchase Bill screen me Final Rate column dikhta hai.")),
	}}
	res, err := newAgent(t, llm).Respond(context.Background(), turn("client", "Final Rate kahan dikhta hai?"))
	if err != nil {
		t.Fatal(err)
	}
	if res.Iterations != 2 || len(res.Usage) != 2 || !strings.Contains(res.Reply.Text, "Final Rate") {
		t.Fatalf("res = %+v", res)
	}
	// The second request carries the tool result with the search hits.
	second, _ := json.Marshal(llm.requests[1]["messages"])
	if !strings.Contains(string(second), `"tool_use_id":"tu_1"`) || !strings.Contains(string(second), `docs/UI.md`) {
		t.Fatalf("tool result missing from second request: %s", second)
	}
	if res.Usage[0].CacheRead != 5000 || res.Usage[0].CostUSD <= 0 {
		t.Errorf("usage not captured: %+v", res.Usage[0])
	}
}

func TestRequestShape(t *testing.T) {
	llm := &fakeLLM{responses: []string{msg("tool_use", reply("ok"))}}
	newAgent(t, llm).Respond(context.Background(), turn("admin", "hi"))
	r := llm.requests[0]
	js, _ := json.Marshal(r)
	for _, want := range []string{
		`"model":"claude-sonnet-5-5"`, `"thinking":{"type":"adaptive"}`, `"ttl":"1h"`, `"effort":"low"`, `"fallbacks":"default"`,
		`"strict":true`, `"additionalProperties":false`, `"cache_control":{"type":"ephemeral"}`,
	} {
		if !strings.Contains(string(js), want) {
			t.Errorf("request missing %s", want)
		}
	}
	if _, ok := r["tool_choice"]; ok {
		t.Error("tool_choice must not be forced on this model")
	}
	sys := r["system"].([]any)
	if len(sys) != 3 || !strings.Contains(fmt.Sprint(sys[2]), "admin (Harshit)") {
		t.Errorf("system blocks: %v", sys)
	}
}

func TestCachedPrefixIsStableAcrossTurnsAndUsers(t *testing.T) {
	llm := &fakeLLM{responses: []string{msg("tool_use", reply("a")), msg("tool_use", reply("b"))}}
	a := newAgent(t, llm)
	a.Respond(context.Background(), turn("client", "pehla sawaal"))
	tt := turn("admin", "second question")
	tt.Summary = "Earlier they talked about GST."
	tt.Now = tt.Now.Add(48 * time.Hour)
	a.Respond(context.Background(), tt)
	prefix := func(r map[string]any) string {
		b, _ := json.Marshal([]any{r["tools"], r["system"].([]any)[:2]})
		return string(b)
	}
	if prefix(llm.requests[0]) != prefix(llm.requests[1]) {
		t.Fatal("tools + system prompt + digest must be byte-identical across turns (prompt cache)")
	}
}

func TestPlainTextFallbackAndSanitize(t *testing.T) {
	llm := &fakeLLM{responses: []string{msg("end_turn", text("Reports me jaiye, `frontend/src/pages/Reports.tsx:12` me Sales Report hai."))}}
	res, err := newAgent(t, llm).Respond(context.Background(), turn("client", "report?"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Reply.Text, "frontend") || strings.Contains(res.Reply.Text, ".tsx") || strings.Contains(res.Reply.Text, "`") {
		t.Fatalf("client reply not sanitized: %q", res.Reply.Text)
	}
	// Admin gets paths untouched.
	llm = &fakeLLM{responses: []string{msg("tool_use", reply("See `frontend/src/pages/Reports.tsx:12`."))}}
	res, _ = newAgent(t, llm).Respond(context.Background(), turn("admin", "where?"))
	if !strings.Contains(res.Reply.Text, "Reports.tsx:12") {
		t.Fatalf("admin reply altered: %q", res.Reply.Text)
	}
}

func TestCostAccountsForCacheTTL(t *testing.T) {
	var m anthropic.BetaMessage
	json.Unmarshal([]byte(`{"id":"x","model":"claude-sonnet-5-5","usage":{"input_tokens":1000000,"output_tokens":1000000,
		"cache_read_input_tokens":1000000,"cache_creation_input_tokens":2000000,
		"cache_creation":{"ephemeral_1h_input_tokens":1000000,"ephemeral_5m_input_tokens":1000000}}}`), &m)
	// in 2 + out 10 + read 0.10 + 5m write 2.50 + 1h write 4 = 18.60
	if got := usageOf("respond", &m).CostUSD; got < 18.599 || got > 18.601 {
		t.Fatalf("cost = %f, want 18.60", got)
	}
}

func TestEmptyReplyIsBouncedBack(t *testing.T) {
	bad, _ := json.Marshal(map[string]any{"text": "  ", "devanagari": "", "echo_transcript": false})
	llm := &fakeLLM{responses: []string{
		msg("tool_use", toolUse("tu_x", "reply", string(bad))),
		msg("tool_use", reply("Theek hai.")),
	}}
	res, err := newAgent(t, llm).Respond(context.Background(), turn("client", "ok"))
	if err != nil || res.Reply.Text != "Theek hai." || res.Iterations != 2 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestIterationCapRefusalAndErrors(t *testing.T) {
	loop := msg("tool_use", toolUse("tu", "search_app_docs", `{"query":"x","scope":"all"}`))
	llm := &fakeLLM{responses: []string{loop, loop, loop, loop, loop}}
	res, err := newAgent(t, llm).Respond(context.Background(), turn("client", "?"))
	if !errors.Is(err, ErrIterationCap) || res.Iterations != 4 {
		t.Fatalf("cap: iterations=%d err=%v", res.Iterations, err)
	}

	llm = &fakeLLM{responses: []string{msg("refusal")}}
	if _, err := newAgent(t, llm).Respond(context.Background(), turn("client", "?")); !errors.Is(err, ErrRefused) {
		t.Fatalf("refusal: %v", err)
	}

	llm = &fakeLLM{err: errors.New("529 overloaded")}
	if _, err := newAgent(t, llm).Respond(context.Background(), turn("client", "?")); err == nil {
		t.Fatal("API error must propagate")
	}

	if _, err := newAgent(t, &fakeLLM{}).Respond(context.Background(), Turn{UserRole: "client",
		History: []HistMsg{{Role: "assistant", Text: "hi"}}}); !errors.Is(err, ErrEmptyHistory) {
		t.Fatalf("empty history: %v", err)
	}
}

func TestDocsUnavailable(t *testing.T) {
	llm := &fakeLLM{responses: []string{
		msg("tool_use", toolUse("tu_1", "read_repo_file", `{"path":"docs/UI.md","start_line":0,"end_line":0}`)),
		msg("tool_use", reply("Abhi check nahi kar pa raha.")),
	}}
	a := newAgent(t, llm)
	a.Docs = func() *appdocs.Index { return nil }
	res, err := a.Respond(context.Background(), turn("client", "?"))
	if err != nil || res.Reply.Text == "" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	sys, _ := json.Marshal(llm.requests[0]["system"])
	if !strings.Contains(string(sys), "could not be loaded") {
		t.Error("digest placeholder missing")
	}
	second, _ := json.Marshal(llm.requests[1]["messages"])
	if !strings.Contains(string(second), `"is_error":true`) {
		t.Error("tool should report docs unavailable as an error result")
	}
}

func TestReadToolSandbox(t *testing.T) {
	idx := testIndex(t)
	if out, isErr := runTool(idx, "read_repo_file", []byte(`{"path":"../../etc/passwd","start_line":0,"end_line":0}`)); !isErr {
		t.Fatalf("traversal allowed: %s", out)
	}
	if _, isErr := runTool(idx, "nope", []byte(`{}`)); !isErr {
		t.Fatal("unknown tool must be an error")
	}
}

func TestBuildMessages(t *testing.T) {
	ms, err := buildMessages([]HistMsg{
		{Role: "assistant", Text: "dropped: history must start with user"},
		{Role: "user", Text: "a"}, {Role: "user", Text: "b"},
		{Role: "assistant", Text: "c"},
		{Role: "user", Text: "  "}, {Role: "user", Text: "d"},
	})
	if err != nil {
		t.Fatal(err)
	}
	js, _ := json.Marshal(ms)
	want := `[{"content":[{"text":"a\n\nb","type":"text"}],"role":"user"},{"content":[{"text":"c","type":"text"}],"role":"assistant"},{"content":[{"text":"d","type":"text"}],"role":"user"}]`
	if string(js) != want {
		t.Fatalf("got  %s\nwant %s", js, want)
	}
	if _, err := buildMessages([]HistMsg{{Role: "user", Text: "q"}, {Role: "assistant", Text: "a"}}); !errors.Is(err, ErrEmptyHistory) {
		t.Fatal("history ending with assistant must be rejected")
	}
}

func TestBuildMessagesAttachments(t *testing.T) {
	ms, err := buildMessages([]HistMsg{
		{Role: "user", Text: "pehle"},
		{Role: "user", Text: "[photo]", Attachments: []Attachment{{Kind: "image", Mime: "image/png", Data: []byte("PNG")}}},
		{Role: "user", Text: "aisa chahiye"},
		{Role: "user", Text: "", Attachments: []Attachment{
			{Kind: "pdf", Data: []byte("%PDF"), Title: "bill.pdf"},
			{Kind: "text", Data: []byte("a,b"), Title: "stock.xlsx"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	js, _ := json.Marshal(ms)
	bs := string(rune(92)) // backslash: JSON escapes < and > as < and >
	js = []byte(strings.NewReplacer(bs+"u003c", "<", bs+"u003e", ">").Replace(string(js)))
	want := `[{"content":[` +
		`{"text":"pehle","type":"text"},` +
		`{"source":{"data":"UE5H","media_type":"image/png","type":"base64"},"type":"image"},` +
		`{"text":"[photo]\n\naisa chahiye","type":"text"},` +
		`{"source":{"data":"JVBERg==","media_type":"application/pdf","type":"base64"},"title":"bill.pdf","type":"document"},` +
		`{"text":"<file name=\"stock.xlsx\">\na,b\n</file>","type":"text"}` +
		`],"role":"user"}]`
	if string(js) != want {
		t.Fatalf("got  %s\nwant %s", js, want)
	}
}

func TestSummarize(t *testing.T) {
	llm := &fakeLLM{responses: []string{msg("end_turn", text("Papa asked about Final Rate."))}}
	s, u, err := newAgent(t, llm).Summarize(context.Background(), "prev", []HistMsg{{Role: "user", Text: "Final rate?"}})
	if err != nil || s != "Papa asked about Final Rate." || u.Route != "summarize" {
		t.Fatalf("s=%q u=%+v err=%v", s, u, err)
	}
	body, _ := json.Marshal(llm.requests[0]["messages"])
	if !strings.Contains(string(body), "previous_summary") || llm.requests[0]["tools"] != nil {
		t.Fatalf("summary request: %s", body)
	}
}

func TestForClient(t *testing.T) {
	cases := map[string]string{
		"Reports kholiye (docs/UI.md:394).":          "Reports kholiye.",
		"Button `Save` dabaiye.":                     "Button Save dabaiye.",
		"Dekhiye:\n```go\nfunc x(){}\n```\nBas.":     "Dekhiye:\n\nBas.",
		"Sales Report me Final Amount 1,250.50 hai.": "Sales Report me Final Amount 1,250.50 hai.",
	}
	for in, want := range cases {
		if got := ForClient(in); got != want {
			t.Errorf("ForClient(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPlainText(t *testing.T) {
	in := "## Steps\nOn **Add Order**, markup affects __Final Rate__.\n\n\n- one\n  * two\n2 * 3 = 6"
	want := "Steps\nOn Add Order, markup affects Final Rate.\n\n• one\n  • two\n2 * 3 = 6"
	if got := PlainText(in); got != want {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestMarkdownStrippedForAdminToo(t *testing.T) {
	llm := &fakeLLM{responses: []string{msg("tool_use", reply("**Final Rate** = rate + markup (`lib/salesOrder.ts`)."))}}
	res, _ := newAgent(t, llm).Respond(context.Background(), turn("admin", "?"))
	if res.Reply.Text != "Final Rate = rate + markup (`lib/salesOrder.ts`)." {
		t.Fatalf("got %q", res.Reply.Text)
	}
}

func TestLongReplyIsBouncedOnce(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("bahut lamba jawab ", 30)) // 90 words > 60 for client
	llm := &fakeLLM{responses: []string{
		msg("tool_use", reply(long)),
		msg("tool_use", reply("Chhota jawab.")),
	}}
	res, err := newAgent(t, llm).Respond(context.Background(), turn("client", "?"))
	if err != nil || res.Reply.Text != "Chhota jawab." || res.Iterations != 2 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	second, _ := json.Marshal(llm.requests[1]["messages"])
	if !strings.Contains(string(second), "too long (90 words)") {
		t.Fatalf("bounce message missing: %s", second)
	}
	// A second over-long reply is accepted rather than looping.
	llm = &fakeLLM{responses: []string{msg("tool_use", reply(long)), msg("tool_use", reply(long))}}
	res, err = newAgent(t, llm).Respond(context.Background(), turn("client", "?"))
	if err != nil || res.Iterations != 2 || len(strings.Fields(res.Reply.Text)) != 90 {
		t.Fatalf("second long reply: iterations=%d err=%v", res.Iterations, err)
	}
	// Admin's limit is higher: 66 words passes for the admin (it would bounce for the client).
	mid := strings.TrimSpace(strings.Repeat("a b c d e f ", 11))
	llm = &fakeLLM{responses: []string{msg("tool_use", reply(mid))}}
	if res, _ = newAgent(t, llm).Respond(context.Background(), turn("admin", "?")); res.Iterations != 1 {
		t.Fatalf("admin 66 words bounced")
	}
}

func TestNotifyAdmin(t *testing.T) {
	note := `{"message":"Wants phone number on orders: \"phone dikhna chahiye\""}`
	llm := &fakeLLM{responses: []string{
		msg("tool_use", toolUse("n1", "notify_admin", note), toolUse("n2", "notify_admin", note)),
		msg("tool_use", reply("Harshit ko bata diya hai.")),
	}}
	res, err := newAgent(t, llm).Respond(context.Background(), turn("client", "phone dikhna chahiye"))
	if err != nil || len(res.AdminNotes) != 1 || !strings.Contains(res.AdminNotes[0], "phone number") {
		t.Fatalf("notes=%v err=%v", res.AdminNotes, err)
	}
	second, _ := json.Marshal(llm.requests[1]["messages"])
	if !strings.Contains(string(second), "Sent to Harshit.") || !strings.Contains(string(second), "Already sent") {
		t.Fatalf("tool results: %s", second)
	}
	// From the admin's own chat it is refused.
	llm = &fakeLLM{responses: []string{msg("tool_use", toolUse("n1", "notify_admin", note)), msg("tool_use", reply("ok"))}}
	res, _ = newAgent(t, llm).Respond(context.Background(), turn("admin", "x"))
	if len(res.AdminNotes) != 0 {
		t.Fatal("admin chat must not produce admin notes")
	}
}

func TestTraceAndCounters(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("lamba ", 70))
	llm := &fakeLLM{responses: []string{
		msg("tool_use", toolUse("tu_1", "search_app_docs", `{"query":"Final Rate","scope":"docs"}`)),
		msg("tool_use", reply(long)),
		msg("tool_use", reply("Chhota.")),
	}}
	res, err := newAgent(t, llm).Respond(context.Background(), turn("client", "?"))
	if err != nil || res.ToolCalls != 1 || res.Rewrites != 1 || res.StopReason != "tool_use" {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	var roles []string
	for _, tr := range res.Trace {
		roles = append(roles, tr.Role+":"+tr.Name)
	}
	want := "system: user: assistant: user: tool_call:search_app_docs tool_result:search_app_docs tool_call:reply tool_result:reply tool_call:reply assistant:"
	if strings.Join(roles, " ") != want {
		t.Fatalf("trace roles = %s", strings.Join(roles, " "))
	}
	if !strings.Contains(res.Trace[0].Content, "elided") || strings.Contains(res.Trace[0].Content, "The Final Rate column is the rate") {
		t.Fatal("digest must be elided from the trace")
	}
}

func TestPlainTextReplyAlsoBouncedWhenLong(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("word ", 80)) // > 70 for admin
	llm := &fakeLLM{responses: []string{
		msg("end_turn", text(long)),
		msg("tool_use", reply("Short answer.")),
	}}
	res, err := newAgent(t, llm).Respond(context.Background(), turn("admin", "?"))
	if err != nil || res.Reply.Text != "Short answer." || res.Rewrites != 1 || res.Iterations != 2 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	second, _ := json.Marshal(llm.requests[1]["messages"])
	if !strings.Contains(string(second), "too long (80 words)") {
		t.Fatalf("bounce missing: %s", second)
	}
}

func TestVoiceModeRequiresDevanagariForClient(t *testing.T) {
	withDev, _ := json.Marshal(map[string]any{"text": "Settings me Updates kholiye.", "devanagari": "Settings में Updates खोलिए।", "echo_transcript": true})
	llm := &fakeLLM{responses: []string{
		msg("tool_use", reply("Settings me Updates kholiye.")), // devanagari missing
		msg("tool_use", toolUse("tu_2", "reply", string(withDev))),
	}}
	tt := turn("client", "(voice) update kaise karu")
	tt.ReplyMode = "voice"
	res, err := newAgent(t, llm).Respond(context.Background(), tt)
	if err != nil || res.Reply.Devanagari != "Settings में Updates खोलिए।" || !res.Reply.EchoTranscript || res.Iterations != 2 {
		t.Fatalf("res=%+v err=%v", res, err)
	}
	sys, _ := json.Marshal(llm.requests[0]["system"])
	if !strings.Contains(string(sys), "Reply mode: voice") {
		t.Fatal("dynamic block must say voice mode")
	}
	// Admin in voice mode: no Devanagari needed.
	llm = &fakeLLM{responses: []string{msg("tool_use", reply("Use Settings."))}}
	ta := turn("admin", "(voice) how to update")
	ta.ReplyMode = "voice"
	if res, err = newAgent(t, llm).Respond(context.Background(), ta); err != nil || res.Iterations != 1 {
		t.Fatalf("admin voice: %+v %v", res, err)
	}
}

// Bundled requests: every request tool offered to the model is routed to RequestTools,
// and draft_spec makes the model say which change it means.
func TestRequestToolsRoutedAndDraftNeedsChangeNumber(t *testing.T) {
	names := map[string]bool{}
	for _, d := range requestToolDefs() {
		tool := d.OfTool
		names[tool.Name] = true
		if !IsRequestTool(tool.Name) {
			t.Errorf("%s is offered but not routed to RequestTools", tool.Name)
		}
		if tool.Name == "draft_spec" && !slices.Contains(tool.InputSchema.Required, "change_number") {
			t.Errorf("draft_spec doesn't require change_number: %v", tool.InputSchema.Required)
		}
	}
	if !names["remove_change"] {
		t.Error("remove_change isn't offered")
	}
}
