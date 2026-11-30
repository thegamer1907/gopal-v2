// Package agent is the intake agent: a manual Claude tool-use loop over the
// Messages API (official Go SDK). Manual rather than the SDK's tool runner because the
// final reply tool must end the turn without another model round-trip, and every
// iteration is capped and usage-logged.
package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/thegamer1907/gopal-v2/bot/internal/appdocs"
)

// LLM is the one Messages API call the agent needs (fakes in tests).
type LLM interface {
	New(ctx context.Context, p anthropic.BetaMessageNewParams) (*anthropic.BetaMessage, error)
}

// SDKClient adapts the SDK client to LLM.
type SDKClient struct{ C anthropic.Client }

func (s SDKClient) New(ctx context.Context, p anthropic.BetaMessageNewParams) (*anthropic.BetaMessage, error) {
	return s.C.Beta.Messages.New(ctx, p)
}

type Agent struct {
	LLM           LLM
	Docs          func() *appdocs.Index // current snapshot; may return nil
	Model         string
	MaxIterations int
	Log           *slog.Logger
}

// HistMsg is one prior message, oldest first. Role: "user" | "assistant".
type HistMsg struct {
	Role        string
	Text        string
	Attachments []Attachment // user messages only; sent to the model before Text
}

// Attachment is a photo or file the model should see with a message.
type Attachment struct {
	Kind  string // image | pdf | text
	Mime  string // image/jpeg|png|gif|webp for images
	Data  []byte // image or PDF bytes, or the extracted text
	Title string // e.g. "stock.xlsx"; shown with text/PDF attachments
}

// block converts an attachment to a content block.
func (a Attachment) block() anthropic.BetaContentBlockParamUnion {
	switch a.Kind {
	case "image":
		return anthropic.NewBetaImageBlock(anthropic.BetaBase64ImageSourceParam{
			Data: base64.StdEncoding.EncodeToString(a.Data), MediaType: anthropic.BetaBase64ImageSourceMediaType(a.Mime)})
	case "pdf":
		b := anthropic.NewBetaDocumentBlock(anthropic.BetaBase64PDFSourceParam{Data: base64.StdEncoding.EncodeToString(a.Data)})
		if a.Title != "" {
			b.OfDocument.Title = anthropic.String(a.Title)
		}
		return b
	default:
		return anthropic.NewBetaTextBlock(fmt.Sprintf("<file name=%q>\n%s\n</file>", a.Title, a.Data))
	}
}

func (a Attachment) traceLine() string {
	if a.Kind == "text" {
		return fmt.Sprintf("[attached %s %q, %d chars]", a.Kind, a.Title, len(a.Data))
	}
	return fmt.Sprintf("[attached %s %s, %d bytes]", a.Kind, a.Title, len(a.Data))
}

type Turn struct {
	UserRole  string // client | admin
	Summary   string
	History   []HistMsg // must end with the user's new message(s)
	ReplyMode string    // "text" (M2) | "voice" (M3)
	Now       time.Time
	// Requests runs the change-request tools (M5); nil = tools not offered.
	Requests RequestTools
	// RequestsContext describes the open/queued/active requests for the system prompt.
	RequestsContext string
}

type Usage struct {
	Route        string
	Model        string
	MessageID    string
	InputTokens  int64
	OutputTokens int64
	CacheRead    int64
	CacheWrite   int64
	CostUSD      float64
}

type Result struct {
	Reply      Reply
	Usage      []Usage
	Iterations int
	AdminNotes []string // notify_admin calls; the runner delivers them with the reply
	ToolCalls  int      // tool calls other than the final reply
	Rewrites   int      // replies bounced back for being too long
	StopReason string   // of the last model response
	// Trace is the turn as an ordered transcript (system, user, tool calls/results,
	// final reply), for logs and the eval. The app-docs digest is elided.
	Trace []TraceTurn
}

// TraceTurn is one transcript entry. Role: system | user | assistant | tool_call | tool_result.
type TraceTurn struct {
	Role    string `json:"role"`
	Name    string `json:"name,omitempty"`
	Content string `json:"content"`
}

func (res *Result) trace(role, name, content string) {
	const max = 6000 // keep traces readable; big file reads are clipped (the system prompt never is)
	if len(content) > max && role != "system" {
		content = content[:max] + "\n…[clipped]"
	}
	res.Trace = append(res.Trace, TraceTurn{Role: role, Name: name, Content: content})
}

func prettyJSON(raw []byte) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return string(raw)
	}
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}

// Hard reply-length limits in words. Longer replies are bounced back once to be
// shortened (the prompt's own limits are a little lower, as targets).
var maxWords = map[string]int{"client": 60, "admin": 70}

var (
	ErrRefused       = errors.New("model declined the request")
	ErrIterationCap  = errors.New("agent hit its iteration cap without replying")
	ErrEmptyHistory  = errors.New("no user message to answer")
	ErrInvalidOutput = errors.New("model produced no usable reply")
)

func (a *Agent) base(system []anthropic.BetaTextBlockParam, effort anthropic.BetaOutputConfigEffort) anthropic.BetaMessageNewParams {
	return anthropic.BetaMessageNewParams{
		Model:        anthropic.Model(a.Model),
		MaxTokens:    16000,
		System:       system,
		Thinking:     anthropic.BetaThinkingConfigParamUnion{OfAdaptive: &anthropic.BetaThinkingConfigAdaptiveParam{}},
		OutputConfig: anthropic.BetaOutputConfigParam{Effort: effort},
		// A policy refusal is re-served by a fallback model inside the same call.
		Fallbacks: anthropic.BetaFallbacksParamOfDefault(),
		Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
		// Automatic (5-minute) breakpoint on the last cacheable block: lets later
		// iterations of the same turn reuse the whole prefix. It sits after the 1h
		// breakpoint, as the API requires (longer TTLs first).
		CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
	}
}

// Respond runs one turn: model ⇄ read-only tools until the model calls reply.
func (a *Agent) Respond(ctx context.Context, t Turn) (Result, error) {
	msgs, err := buildMessages(t.History)
	if err != nil {
		return Result{}, err
	}
	digest := "(The app documentation could not be loaded right now.)"
	idx := a.Docs()
	if idx != nil {
		digest = "# App documentation (always included)\n" + idx.Digest()
	}
	mode := t.ReplyMode
	if mode == "" {
		mode = "text"
	}
	p := a.base([]anthropic.BetaTextBlockParam{
		{Text: systemPrompt},
		// Explicit 1-hour breakpoint: tools + prompt + digest (~20k tokens) are identical
		// for every turn and user, and the client's messages are spread out, so a 5-minute
		// cache would mostly miss. A 1h write costs 2× input once; each hit costs 0.1×.
		{Text: digest, CacheControl: anthropic.BetaCacheControlEphemeralParam{TTL: anthropic.BetaCacheControlEphemeralTTLTTL1h}},
		{Text: dynamicBlock(t.UserRole, t.Summary, mode, t.Now, t.RequestsContext)},
	}, anthropic.BetaOutputConfigEffortLow)
	p.Tools = toolDefs()
	if t.Requests != nil {
		p.Tools = append(requestToolDefs(), p.Tools...)
	}
	p.Messages = msgs

	var res Result
	res.trace("system", "", systemPrompt+"\n\n[app documentation digest: "+fmt.Sprint(len(digest))+" chars, elided]\n\n"+
		dynamicBlock(t.UserRole, t.Summary, mode, t.Now, t.RequestsContext))
	for _, m := range t.History {
		role := "user"
		if m.Role == "assistant" {
			role = "assistant"
		}
		text := m.Text
		for _, a := range m.Attachments {
			text = a.traceLine() + "\n" + text
		}
		res.trace(role, "", text)
	}
	bounced, devBounced := false, false
	maxIter := a.MaxIterations
	if maxIter <= 0 {
		maxIter = 8
	}
	for res.Iterations < maxIter {
		res.Iterations++
		resp, err := a.LLM.New(ctx, p)
		if err != nil {
			return res, err
		}
		res.Usage = append(res.Usage, usageOf("respond", resp))
		res.StopReason = string(resp.StopReason)
		if resp.StopReason == anthropic.BetaStopReasonRefusal {
			return res, ErrRefused
		}
		p.Messages = append(p.Messages, resp.ToParam())

		var (
			results []anthropic.BetaContentBlockParamUnion
			texts   []string
		)
		for _, block := range resp.Content {
			switch b := block.AsAny().(type) {
			case anthropic.BetaTextBlock:
				texts = append(texts, b.Text)
			case anthropic.BetaToolUseBlock:
				raw := []byte(b.JSON.Input.Raw())
				res.trace("tool_call", b.Name, prettyJSON(raw))
				if b.Name != "reply" {
					res.ToolCalls++
				}
				if b.Name == "reply" {
					var r Reply
					if err := json.Unmarshal(raw, &r); err != nil || strings.TrimSpace(r.Text) == "" {
						results = append(results, anthropic.NewBetaToolResultBlock(b.ID, "reply.text must be a non-empty message", true))
						res.trace("tool_result", b.Name, "reply.text must be a non-empty message")
						continue
					}
					if mode == "voice" && t.UserRole == "client" && strings.TrimSpace(r.Devanagari) == "" && !devBounced {
						devBounced = true
						msg := "Not sent: reply mode is voice, so devanagari must contain the same message in Devanagari script. Call reply again."
						results = append(results, anthropic.NewBetaToolResultBlock(b.ID, msg, true))
						res.trace("tool_result", b.Name, msg)
						continue
					}
					if n, limit := len(strings.Fields(r.Text)), maxWords[t.UserRole]; limit > 0 && n > limit && !bounced {
						bounced = true
						res.Rewrites++
						msg := fmt.Sprintf("Not sent: too long (%d words). Call reply again with at most %d words, keeping only the direct answer.", n, limit)
						results = append(results, anthropic.NewBetaToolResultBlock(b.ID, msg, true))
						res.trace("tool_result", b.Name, msg)
						continue
					}
					res.Reply = finalize(r, t.UserRole)
					res.trace("assistant", "", res.Reply.Text)
					return res, nil
				}
				if IsRequestTool(b.Name) && t.Requests != nil {
					out, isErr := t.Requests.RunRequestTool(ctx, b.Name, raw)
					results = append(results, anthropic.NewBetaToolResultBlock(b.ID, out, isErr))
					res.trace("tool_result", b.Name, out)
					continue
				}
				if b.Name == "notify_admin" {
					out, isErr := res.notifyAdmin(t.UserRole, raw)
					results = append(results, anthropic.NewBetaToolResultBlock(b.ID, out, isErr))
					res.trace("tool_result", b.Name, out)
					continue
				}
				out, isErr := runTool(idx, b.Name, raw)
				res.trace("tool_result", b.Name, out)
				a.Log.Debug("agent tool", "tool", b.Name, "input", string(raw), "is_error", isErr, "result_bytes", len(out))
				results = append(results, anthropic.NewBetaToolResultBlock(b.ID, out, isErr))
			}
		}
		if len(results) > 0 {
			p.Messages = append(p.Messages, anthropic.NewBetaUserMessage(results...))
			continue
		}
		// The model answered in plain text instead of calling reply: accept it, under
		// the same length limit as reply (bounced once as a user message, since there's
		// no tool call to answer).
		if txt := strings.TrimSpace(strings.Join(texts, "\n")); txt != "" {
			if n, limit := len(strings.Fields(txt)), maxWords[t.UserRole]; limit > 0 && n > limit && !bounced {
				bounced = true
				res.Rewrites++
				msg := fmt.Sprintf("Not sent: too long (%d words). Call reply with at most %d words, keeping only the direct answer.", n, limit)
				p.Messages = append(p.Messages, anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(msg)))
				res.trace("user", "", msg)
				continue
			}
			a.Log.Warn("agent replied without the reply tool", "stop_reason", resp.StopReason)
			res.Reply = finalize(Reply{Text: txt}, t.UserRole)
			res.trace("assistant", "", res.Reply.Text)
			return res, nil
		}
		return res, fmt.Errorf("%w (stop_reason %s)", ErrInvalidOutput, resp.StopReason)
	}
	return res, ErrIterationCap
}

func (res *Result) notifyAdmin(role string, raw []byte) (string, bool) {
	if role == "admin" {
		return "You are already talking to the admin; just reply.", true
	}
	var in struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &in); err != nil || strings.TrimSpace(in.Message) == "" {
		return "invalid input: need a non-empty message", true
	}
	msg := strings.TrimSpace(in.Message)
	for _, n := range res.AdminNotes {
		if n == msg {
			return "Already sent to Harshit.", false
		}
	}
	if len(res.AdminNotes) >= 2 {
		return "Not sent: at most two notes per turn.", true
	}
	res.AdminNotes = append(res.AdminNotes, msg)
	return "Sent to Harshit.", false
}

// Summarize folds older messages into the running summary (no tools, low effort).
func (a *Agent) Summarize(ctx context.Context, prev string, older []HistMsg) (string, Usage, error) {
	var b strings.Builder
	if prev != "" {
		fmt.Fprintf(&b, "<previous_summary>\n%s\n</previous_summary>\n", prev)
	}
	b.WriteString("<new_messages>\n")
	for _, m := range older {
		who := "User"
		if m.Role == "assistant" {
			who = "Assistant"
		}
		fmt.Fprintf(&b, "%s: %s\n", who, m.Text)
	}
	b.WriteString("</new_messages>")
	p := a.base([]anthropic.BetaTextBlockParam{{Text: summaryPrompt}}, anthropic.BetaOutputConfigEffortLow)
	p.MaxTokens = 2000
	p.Messages = []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(b.String()))}
	resp, err := a.LLM.New(ctx, p)
	if err != nil {
		return "", Usage{}, err
	}
	u := usageOf("summarize", resp)
	if resp.StopReason == anthropic.BetaStopReasonRefusal {
		return "", u, ErrRefused
	}
	var out []string
	for _, block := range resp.Content {
		if t, ok := block.AsAny().(anthropic.BetaTextBlock); ok {
			out = append(out, t.Text)
		}
	}
	s := strings.TrimSpace(strings.Join(out, "\n"))
	if s == "" {
		return "", u, ErrInvalidOutput
	}
	return s, u, nil
}

func finalize(r Reply, role string) Reply {
	if role == "client" {
		r.Text = ForClient(r.Text)
	}
	r.Text = PlainText(r.Text)
	return r
}

// buildMessages turns stored history into alternating user/assistant turns that
// start and end with the user, merging consecutive messages from the same side.
// Attachments go just before the text of the message they came with; consecutive
// texts with no attachment between them are joined into one text block.
func buildMessages(h []HistMsg) ([]anthropic.BetaMessageParam, error) {
	type turn struct {
		role   string
		blocks []anthropic.BetaContentBlockParamUnion
		texts  []string // pending text, flushed as one block
	}
	flush := func(t *turn) {
		if len(t.texts) > 0 {
			t.blocks = append(t.blocks, anthropic.NewBetaTextBlock(strings.Join(t.texts, "\n\n")))
			t.texts = nil
		}
	}
	var turns []*turn
	for _, m := range h {
		txt := strings.TrimSpace(m.Text)
		role := "user"
		if m.Role == "assistant" {
			role = "assistant"
			m.Attachments = nil
		}
		if txt == "" && len(m.Attachments) == 0 {
			continue
		}
		if len(turns) == 0 && role == "assistant" {
			continue // history must start with the user
		}
		if n := len(turns); n == 0 || turns[n-1].role != role {
			turns = append(turns, &turn{role: role})
		}
		t := turns[len(turns)-1]
		if len(m.Attachments) > 0 {
			flush(t)
			for _, a := range m.Attachments {
				t.blocks = append(t.blocks, a.block())
			}
		}
		if txt != "" {
			t.texts = append(t.texts, txt)
		}
	}
	if len(turns) == 0 || turns[len(turns)-1].role != "user" {
		return nil, ErrEmptyHistory
	}
	out := make([]anthropic.BetaMessageParam, 0, len(turns))
	for _, t := range turns {
		flush(t)
		if t.role == "user" {
			out = append(out, anthropic.NewBetaUserMessage(t.blocks...))
		} else {
			out = append(out, anthropic.BetaMessageParam{OfAssistant: &anthropic.BetaAssistantMessageParam{Content: t.blocks}})
		}
	}
	return out, nil
}

// Per-million-token USD prices (first-party API, cached 2026-11). Cache writes cost
// 1.25× input for the 5-minute TTL and 2× for the 1-hour TTL. Unknown models cost 0
// (still logged by tokens).
var prices = map[string]struct{ in, out, cacheRead float64 }{
	"claude-sonnet-5-5": {2, 10, 0.10},
	"claude-opus-5-5":   {4, 20, 0.20},
}

func usageOf(route string, m *anthropic.BetaMessage) Usage {
	u := Usage{
		Route: route, Model: string(m.Model), MessageID: m.ID,
		InputTokens: m.Usage.InputTokens, OutputTokens: m.Usage.OutputTokens,
		CacheRead: m.Usage.CacheReadInputTokens, CacheWrite: m.Usage.CacheCreationInputTokens,
	}
	if p, ok := prices[u.Model]; ok {
		w1h := m.Usage.CacheCreation.Ephemeral1hInputTokens
		w5m := u.CacheWrite - w1h // the breakdown may be absent; treat the rest as 5m
		u.CostUSD = (float64(u.InputTokens)*p.in + float64(w5m)*p.in*1.25 + float64(w1h)*p.in*2 +
			float64(u.CacheRead)*p.cacheRead + float64(u.OutputTokens)*p.out) / 1e6
	}
	return u
}

// UsageFromMessage exposes the per-call usage/cost accounting (used by the eval's judge).
func UsageFromMessage(route string, m *anthropic.BetaMessage) Usage { return usageOf(route, m) }
