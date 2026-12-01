package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/thegamer1907/gopal-v2/bot/internal/appdocs"
)

// Tool schemas are strict, with every property required: optional values are
// expressed as "" / 0, so the inputs validate the same way under any strict-mode
// rules for optional fields.

func strictTool(name, desc string, props map[string]any, required []string) anthropic.BetaToolUnionParam {
	return anthropic.BetaToolUnionParam{OfTool: &anthropic.BetaToolParam{
		Name:        name,
		Description: anthropic.String(desc),
		Strict:      anthropic.Bool(true),
		InputSchema: anthropic.BetaToolInputSchemaParam{
			Properties:  props,
			Required:    required,
			ExtraFields: map[string]any{"additionalProperties": false},
		},
	}}
}

// RequestTools runs the change-request tools (draft_spec, remove_change, propose_spec_for_confirmation,
// cancel_request) against the request state machine. The runner implements it per
// turn; nil means the tools aren't offered.
type RequestTools interface {
	RunRequestTool(ctx context.Context, name string, input []byte) (out string, isError bool)
}

// IsRequestTool reports whether a tool name belongs to RequestTools.
func IsRequestTool(name string) bool {
	return name == "draft_spec" || name == "remove_change" || name == "propose_spec_for_confirmation" || name == "cancel_request" || name == "request_changes"
}

func requestToolDefs() []anthropic.BetaToolUnionParam {
	strs := map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	return []anthropic.BetaToolUnionParam{
		strictTool("draft_spec",
			"Add or update one change in this user's open request. A request collects several changes (at most 5) that are built together after the ✅ tap; each user has one open request. "+
				"change_number 0 adds a new change (and starts a request if there's none); 1, 2, … replaces that change with what you send, so send all its fields each time. "+
				"Call it as soon as a change to the app is asked for, with what you know so far, and again as details become clear. Write it in English. "+
				"The repository is public: never put customer names, phone numbers, GST numbers or amounts from his business into it.",
			map[string]any{
				"change_number":       map[string]any{"type": "integer", "description": "0 to add a new change; otherwise the number of the change to replace, as listed in the Requests section."},
				"title":               map[string]any{"type": "string", "description": "Short, imperative, e.g. \"Show total row in bold on Sales Report\"."},
				"problem":             map[string]any{"type": "string", "description": "What is wrong or missing today, or \"\"."},
				"desired_behavior":    map[string]any{"type": "string", "description": "What the app should do, concretely (screen, button, column)."},
				"acceptance_criteria": strs,
				"out_of_scope":        strs,
				"client_quotes":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "His own words about this change, verbatim as received (voice transcripts as heard)."},
				"photo_notes":         map[string]any{"type": "string", "description": "If he sent photos or files about it: what in them matters (layout, columns, totals), in words. Photos are never uploaded. Otherwise \"\"."},
			},
			[]string{"change_number", "title", "problem", "desired_behavior", "acceptance_criteria", "out_of_scope", "client_quotes", "photo_notes"}),
		strictTool("remove_change",
			"Take one change out of this user's open request, when he no longer wants that part. To drop the whole request, use cancel_request instead.",
			map[string]any{
				"change_number": map[string]any{"type": "integer", "description": "The change's number, as listed in the Requests section."},
			},
			[]string{"change_number"}),
		strictTool("propose_spec_for_confirmation",
			"Read all the changes in the request back to the user, with buttons ✅ build it now / ➕ add another change / ✏️ change / ❌ drop. Call it each time the newest change is clear and you have no open questions. "+
				"Nothing gets built until the user taps ✅. The read-back is sent as part of your reply message, after your reply text, so keep the reply to one short line asking whether there's anything else or whether to start building.",
			map[string]any{
				"readback":            map[string]any{"type": "string", "description": "What will change, using the app's screen and button names: one short numbered line per change (\"1. …\"), or 2 to 4 short lines when there's only one. Roman Hindi for the client (no technical words), English for the admin."},
				"readback_devanagari": map[string]any{"type": "string", "description": "The same read-back in Devanagari when the reply mode is voice and you're talking to the client; otherwise \"\"."},
			},
			[]string{"readback", "readback_devanagari"}),
		strictTool("request_changes",
			"Send a change to Claude for a request that is being built or whose demo was shown (state \"being built\" or \"demo sent\"): what's wrong or different from what he wants. "+
				"Use this, not draft_spec, for changes to that same request; a new, unrelated wish is a new request. Write the instruction in English, precise and checkable in the app; keep his words in client_quotes. "+
				"The new version comes back as a new demo.",
			map[string]any{
				"request_id":     map[string]any{"type": "integer", "description": "The request number from the Requests section."},
				"instruction_en": map[string]any{"type": "string", "description": "What to change, e.g. \"Make the total row bold too, not only the header.\""},
				"client_quotes":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			},
			[]string{"request_id", "instruction_en", "client_quotes"}),
		strictTool("cancel_request",
			"Ask the user to confirm dropping one of their requests (sends Yes/No buttons; it's cancelled only on the tap). Use when they say they don't want it any more.",
			map[string]any{
				"request_id": map[string]any{"type": "integer", "description": "The request number from the Requests section."},
			},
			[]string{"request_id"}),
	}
}

func toolDefs() []anthropic.BetaToolUnionParam {
	return []anthropic.BetaToolUnionParam{
		strictTool("search_app_docs",
			"Search the gopal-v2 app's documentation and source code. Returns up to 10 matching lines, each with its file path, line number and section heading. Use English feature or screen names (e.g. \"Final Rate\", \"Sales Report\", \"pack size\"). scope: \"docs\" for product docs (best for how-to questions), \"frontend\" for screen code, \"go\" for backend code, or \"all\".",
			map[string]any{
				"query": map[string]any{"type": "string", "description": "A few keywords."},
				"scope": map[string]any{"type": "string", "enum": []string{"docs", "frontend", "go", "all"}},
			},
			[]string{"query", "scope"}),
		strictTool("read_repo_file",
			"Read lines of one file from the app repository (paths as returned by search_app_docs, e.g. \"docs/UI.md\"). At most 400 lines per call. Use start_line 0 and end_line 0 to read from the start.",
			map[string]any{
				"path":       map[string]any{"type": "string"},
				"start_line": map[string]any{"type": "integer", "description": "1-based first line, or 0 for the start."},
				"end_line":   map[string]any{"type": "integer", "description": "1-based last line (inclusive), or 0 for as far as allowed."},
			},
			[]string{"path", "start_line", "end_line"}),
		strictTool("notify_admin",
			"Send Harshit (the admin) a short note on Telegram about something from the client he needs to know that isn't handled by the request tools: a problem you can't solve, a follow-up like \"kab tak?\", or a wish to talk to Harshit. Write it in English and include the client's own words in quotes. Use it at most once per turn.",
			map[string]any{
				"message": map[string]any{"type": "string"},
			},
			[]string{"message"}),
		strictTool("reply",
			"Send your final message to the user. Call it exactly once, as the last thing you do in a turn.",
			map[string]any{
				"text":            map[string]any{"type": "string", "description": "The message: Roman Hindi for the client, English for the admin."},
				"devanagari":      map[string]any{"type": "string", "description": "The same message in Devanagari when the reply mode is voice; otherwise an empty string."},
				"echo_transcript": map[string]any{"type": "boolean"},
			},
			[]string{"text", "devanagari", "echo_transcript"}),
	}
}

// Reply is the final user-facing output of a turn.
type Reply struct {
	Text           string `json:"text"`
	Devanagari     string `json:"devanagari"`
	EchoTranscript bool   `json:"echo_transcript"`
}

// runTool executes a read-only tool. The returned string goes back to the model as the
// tool_result; isError marks bad input so the model can correct itself.
func runTool(idx *appdocs.Index, name string, raw []byte) (out string, isError bool) {
	if idx == nil && (name == "search_app_docs" || name == "read_repo_file") {
		return "The app documentation copy is not available right now. Tell the user you can't check the details at the moment.", true
	}
	switch name {
	case "search_app_docs":
		var in struct {
			Query string `json:"query"`
			Scope string `json:"scope"`
		}
		if err := json.Unmarshal(raw, &in); err != nil || strings.TrimSpace(in.Query) == "" {
			return "invalid input: need a non-empty query", true
		}
		hits := idx.Search(in.Query, in.Scope, 10)
		if len(hits) == 0 {
			return "No matches. Try different or fewer English keywords, or scope \"all\".", false
		}
		b, _ := json.Marshal(hits)
		return string(b), false
	case "read_repo_file":
		var in struct {
			Path      string `json:"path"`
			StartLine int    `json:"start_line"`
			EndLine   int    `json:"end_line"`
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			return "invalid input: " + err.Error(), true
		}
		text, err := idx.Read(in.Path, in.StartLine, in.EndLine)
		if err != nil {
			return err.Error() + ". Use a path returned by search_app_docs.", true
		}
		return text, false
	default:
		return fmt.Sprintf("unknown tool %q", name), true
	}
}

// RunReadTool runs one read-only tool (search_app_docs / read_repo_file) exactly as the
// agent does. The eval uses it to rebuild, from a trace's tool calls, the full evidence
// the agent saw (traces clip long tool results).
func RunReadTool(idx *appdocs.Index, name string, input []byte) (string, bool) {
	if name != "search_app_docs" && name != "read_repo_file" {
		return "not a read-only tool", true
	}
	return runTool(idx, name, input)
}
