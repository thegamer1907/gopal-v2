package agent

import (
	"regexp"
	"strings"
)

var (
	codeFence = regexp.MustCompile("(?s)```.*?```")
	// Repo-ish file paths, optionally with :line (e.g. frontend/src/pages/Reports.tsx:12).
	filePath   = regexp.MustCompile(`\(?\b[\w.-]+(?:/[\w.-]+)*\.(?:go|tsx?|jsx?|md|json|ya?ml|sql|css)(?::\d+(?:-\d+)?)?\b\)?`)
	inlineCode = regexp.MustCompile("`([^`\n]*)`")
	spaces     = regexp.MustCompile(`[ \t]{2,}`)

	mdBold    = regexp.MustCompile(`\*\*([^*\n]+)\*\*|__([^_\n]+)__`)
	mdHeading = regexp.MustCompile(`(?m)^#{1,6}[ \t]+`)
	mdBullet  = regexp.MustCompile(`(?m)^([ \t]*)[-*][ \t]+`)
	blankRuns = regexp.MustCompile(`\n{3,}`)
)

// PlainText removes markdown that Telegram would show literally (messages are sent
// without parse_mode): bold markers, heading hashes, and "-"/"*" bullets (turned into
// "• "). Applied to every reply, admin included.
func PlainText(s string) string {
	s = mdBold.ReplaceAllString(s, "$1$2")
	s = mdHeading.ReplaceAllString(s, "")
	s = mdBullet.ReplaceAllString(s, "$1• ")
	s = blankRuns.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

// ForClient is a last line of defence for client-bound text: the prompt already says
// no technical detail, and this strips code blocks and file paths if any slip through.
func ForClient(s string) string {
	s = codeFence.ReplaceAllString(s, "")
	s = filePath.ReplaceAllString(s, "")
	s = inlineCode.ReplaceAllString(s, "$1")
	s = spaces.ReplaceAllString(s, " ")
	s = strings.ReplaceAll(s, " .", ".")
	s = strings.ReplaceAll(s, " ,", ",")
	return strings.TrimSpace(s)
}
