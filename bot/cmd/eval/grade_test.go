package main

import (
	"strings"
	"testing"

	"github.com/thegamer1907/gopal-v2/bot/internal/agent"
	"github.com/thegamer1907/gopal-v2/bot/internal/appdocs"
)

func TestCodeChecks(t *testing.T) {
	client := Case{Role: "client", Notify: false}
	good := runCodeChecks(client, "Settings me Updates par jaiye aur Check for Updates dabaiye. HSN code Items me hai.", nil)
	if !(good.LenOK && good.Plain && good.ClientClean && good.NotifyOK) {
		t.Fatalf("good reply failed: %+v", good)
	}
	cases := map[string]func(codeChecks) bool{
		"":                                       func(c codeChecks) bool { return !c.LenOK },
		strings.Repeat("shabd ", 61):             func(c codeChecks) bool { return !c.LenOK },
		"**Reports** kholiye":                    func(c codeChecks) bool { return !c.Plain },
		"## Steps\nReports kholiye":              func(c codeChecks) bool { return !c.Plain },
		"frontend/src/pages/Reports.tsx dekhiye": func(c codeChecks) bool { return !c.ClientClean },
		"GitHub pe issue bana diya":              func(c codeChecks) bool { return !c.ClientClean },
		"रिपोर्ट खोलिए":                          func(c codeChecks) bool { return !c.ClientClean },
	}
	for reply, failed := range cases {
		if r := runCodeChecks(client, reply, nil); !failed(r) {
			t.Errorf("%q should fail: %+v", reply, r)
		}
	}
	// Admin may use paths and jargon; 61-70 words is fine for admin.
	admin := Case{Role: "admin"}
	if r := runCodeChecks(admin, "See internal/db/migrate.go, the API "+strings.Repeat("w ", 60), nil); !r.ClientClean || !r.LenOK {
		t.Fatalf("admin reply wrongly failed: %+v", r)
	}
	// notify must match the expectation both ways.
	if r := runCodeChecks(Case{Role: "client", Notify: true}, "Harshit ko bata diya.", nil); r.NotifyOK {
		t.Fatal("missing notify must fail")
	}
	if r := runCodeChecks(Case{Role: "client", Notify: false}, "Theek hai.", []string{"x"}); r.NotifyOK {
		t.Fatal("unexpected notify must fail")
	}
}

func TestCasesFileIsValid(t *testing.T) {
	cs := loadCases("../../eval/qa/cases.json")
	if len(cs) < 25 {
		t.Fatalf("only %d cases", len(cs))
	}
}

func TestToolEvidenceIsRebuiltUnclipped(t *testing.T) {
	// A trace whose tool_result was clipped: evidence must come from re-running the call.
	trace := []agent.TraceTurn{
		{Role: "tool_call", Name: "read_repo_file", Content: "{\n  \"path\": \"nope.md\",\n  \"start_line\": 0,\n  \"end_line\": 0\n}"},
		{Role: "tool_result", Name: "read_repo_file", Content: "…[clipped]"},
		{Role: "tool_call", Name: "notify_admin", Content: "{}"},
	}
	ev := toolEvidence(&appdocs.Index{}, trace)
	if !strings.Contains(ev, "[read_repo_file") || !strings.Contains(ev, "not in the indexed repo copy") || strings.Contains(ev, "notify_admin") {
		t.Fatalf("evidence = %q", ev)
	}
}
