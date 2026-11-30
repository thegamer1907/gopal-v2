package agent

import (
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
			"Send Harshit (the admin) a short note on Telegram: a change request, a bug report or anything else from the client that he needs to know about. Write it in English and include the client's own words in quotes. Use it at most once per turn.",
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
