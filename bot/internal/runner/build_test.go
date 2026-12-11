package runner

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/thegamer1907/gopal-v2/bot/internal/github"
	"github.com/thegamer1907/gopal-v2/bot/internal/store"
)

const prBody = `Closes #100

<!-- demo
/purchase-bills
-->

## For the client
<!-- for-client:start -->
Sales Report me total wali line ab bold dikhegi.

Sales Report में total वाली line अब bold दिखेगी।
<!-- for-client:end -->

## For Harshit
<!-- for-harshit:start -->
- tests added
<!-- for-harshit:end -->`

func demoZip(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for name, body := range map[string]string{
		"manifest.json":                `{"source":"claude","notes":[],"shots":[{"route":"/purchase-bills","title":"View/Edit Bills","source":"claude","before":"before/01-purchase-bills.png","after":"after/01-purchase-bills.png"}]}`,
		"before/01-purchase-bills.png": "PNG-before", "after/01-purchase-bills.png": "PNG-after",
	} {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	return b.Bytes()
}

// planning gets a client request to "planning" with issue #100 (Claude to post its plan).
func (e *env) planning(gh *fakeIssues) *Runner {
	e.t.Helper()
	r := e.requestRunner(gh)
	r.MediaDir = e.t.TempDir()
	e.proposeAsClient(r, 1, "total bold karo")
	e.tg.batches = [][]json.RawMessage{{callbackUpdate(2, clientID, clientID, 5001, e.buttonData("✅"))}}
	e.cycle(r)
	if x := e.req(1); x.State != "planning" || x.IssueNumber != 100 {
		e.t.Fatalf("planning: %+v", x)
	}
	return r
}

const emptyPlan = "<!-- gopal-bot:plan -->\n```json\n{\"summary\":\"Bold the total row in the Sales Report.\",\"schema_change\":{\"needed\":false,\"migration_sql\":\"\",\"why\":\"\"},\"questions\":[]}\n```"

// building gets a client request to "building" with issue #100: ✅, then a plan with
// nothing to decide. The "@claude build" comment that follows is cleared, so tests see
// only their own comments.
func (e *env) building(gh *fakeIssues) *Runner {
	e.t.Helper()
	r := e.planning(gh)
	gh.claude(100, emptyPlan)
	e.reconcile(r)
	if x := e.req(1); x.State != "building" {
		e.t.Fatalf("building: %+v", x)
	}
	gh.b().comments = nil
	return r
}

func (e *env) reconcile(r *Runner) {
	e.t.Helper()
	if err := r.Reconcile(context.Background()); err != nil {
		e.t.Fatal(err)
	}
	e.drain(r)
}

func (e *env) req(id int64) store.Request {
	e.t.Helper()
	x, err := e.s.Q().RequestByID(context.Background(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	return x
}

func openPR(head string) github.PR {
	ok := true
	p := github.PR{Number: 5, URL: "https://github.com/o/r/pull/5", State: "open", Title: "[bot] Bold total row", Body: prBody, Mergeable: &ok}
	p.Head.SHA = head
	return p
}

func (gh *fakeIssues) ci(head string, runID int64, conclusion string, withDemo bool) {
	b := gh.b()
	b.runs[head] = append(b.runs[head], github.Run{ID: runID, Event: "pull_request", Status: "completed", Conclusion: conclusion, HeadSHA: head, URL: "run-url"})
	if withDemo {
		b.artifacts[runID] = nil
	}
	if conclusion == "failure" {
		b.jobs[runID] = []github.Job{{Name: "checks", Conclusion: "failure"}, {Name: "bot", Conclusion: "success"}}
	}
}

func lastTo(e *env, chat int64) string {
	got := e.sentTo(chat)
	if len(got) == 0 {
		return ""
	}
	return got[len(got)-1]
}

func TestBuildDemoShipRelease(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{}
	r := e.building(gh)
	gh.b().tags = []string{"v0.15.1", "v0.15.0"}

	// Queue a second request behind it.
	e.ag.tools = []toolCall{{"draft_spec", strings.Replace(fullSpec, "Bold total row", "Second thing", 1)}, {"propose_spec_for_confirmation", `{"readback":"Doosra.","readback_devanagari":""}`}}
	e.tg.batches = [][]json.RawMessage{{update(3, adminID, "private", "another")}}
	e.cycle(r)
	e.tg.batches = [][]json.RawMessage{{callbackUpdate(4, adminID, adminID, 5002, e.buttonData("✅"))}}
	e.cycle(r)

	e.reconcile(r) // no PR yet: nothing
	if e.req(1).PRNumber != 0 {
		t.Fatal("PR from nowhere")
	}
	gh.b().prs = []github.PR{openPR("aaa")}
	e.reconcile(r)
	if x := e.req(1); x.PRNumber != 5 || x.HeadSHA != "aaa" || !strings.HasPrefix(lastTo(e, adminID), "🔧 Claude opened PR #5") {
		t.Fatalf("PR not tracked: %+v / %q", x, lastTo(e, adminID))
	}

	// CI running: nothing. CI green with a demo: the demo goes out.
	gh.b().runs["aaa"] = []github.Run{{ID: 10, Event: "pull_request", Status: "in_progress", HeadSHA: "aaa"}}
	e.reconcile(r)
	if e.req(1).State != "building" {
		t.Fatal("demo before CI finished")
	}
	gh.b().runs["aaa"] = nil
	gh.ci("aaa", 11, "success", true)
	gh.b().artifacts[11] = demoZip(t)
	e.reconcile(r)
	if x := e.req(1); x.State != "demo_sent" {
		t.Fatalf("state %s", x.State)
	}
	client := e.sentTo(clientID)
	intro := client[len(client)-1]
	if !strings.HasPrefix(intro, "✨ Aapka kaam taiyaar hai: Bold total row on Sales Report\n\nSales Report me total wali line ab bold dikhegi.") {
		t.Fatalf("intro %q", intro)
	}
	if len(e.tg.albums) != 2 || e.tg.albums[0].chatID != clientID || strings.Join(e.tg.albums[0].captions, "|") != "Pehle: View/Edit Bills|Ab: View/Edit Bills" ||
		e.tg.albums[1].chatID != adminID || strings.Join(e.tg.albums[1].captions, "|") != "Before: View/Edit Bills|After: View/Edit Bills" {
		t.Fatalf("albums %+v", e.tg.albums)
	}
	q := e.tg.buttons[len(e.tg.buttons)-1]
	if q.ChatID != clientID || q.Text != "Ye naya version theek hai?" || q.Rows[0][0].Text != "🚀 Haan, naya version bhejo" {
		t.Fatalf("buttons %+v", q)
	}
	if !strings.Contains(strings.Join(e.sentTo(adminID), "\n"), "📸 Demo sent to the client for request #1") {
		t.Fatalf("admin %q", e.sentTo(adminID))
	}
	e.reconcile(r) // nothing new
	if len(e.tg.albums) != 2 {
		t.Fatal("demo sent twice")
	}

	// 🚀 → checks pass → merge → tag v0.15.2 → releasing.
	e.tg.batches = [][]json.RawMessage{{callbackUpdate(5, clientID, clientID, 5003, e.buttonData("🚀"))}}
	e.cycle(r)
	x := e.req(1)
	if x.State != "releasing" || x.Tag != "v0.15.2" || x.MergeSHA != "merge-aaa" || gh.b().tagged["v0.15.2"] != "merge-aaa" ||
		strings.Join(gh.b().merges, ",") != "#5@aaa" {
		t.Fatalf("ship: %+v merges %v tags %v", x, gh.b().merges, gh.b().tagged)
	}
	if !strings.HasPrefix(lastTo(e, clientID), "🚀 Naya version ban raha hai") || !strings.HasPrefix(lastTo(e, adminID), "🚢 Merged PR #5 and tagged v0.15.2") {
		t.Fatalf("client %q admin %q", lastTo(e, clientID), lastTo(e, adminID))
	}

	// Release published → released; the queued request starts.
	e.reconcile(r)
	if e.req(1).State != "releasing" {
		t.Fatal("released before the release exists")
	}
	gh.b().releases["v0.15.2"] = github.Release{URL: "https://github.com/o/r/releases/tag/v0.15.2"}
	e.reconcile(r)
	if x := e.req(1); x.State != "released" || x.ReleaseURL == "" {
		t.Fatalf("%+v", x)
	}
	if !strings.Contains(strings.Join(e.sentTo(clientID), "\n"), `Updates me "Check for Updates" dabaiye`) {
		t.Fatalf("client %q", e.sentTo(clientID))
	}
	if x := e.req(2); x.State != "planning" || x.IssueNumber == 0 {
		t.Fatalf("next request %+v", x)
	}
}

func TestCIFailuresThenStall(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{}
	r := e.building(gh)
	gh.b().prs = []github.PR{openPR("aaa")}
	e.reconcile(r)
	gh.ci("aaa", 21, "failure", false)
	e.reconcile(r)
	e.reconcile(r) // same run: handled once
	if c := gh.b().comments; len(c) != 1 || c[0].number != 5 || !strings.HasPrefix(c[0].body, "@claude CI failed on aaa in: checks.") {
		t.Fatalf("comments %+v", c)
	}
	// Claude pushes a fix that also fails, twice.
	for i, head := range []string{"bbb", "ccc"} {
		gh.b().prs[0].Head.SHA = head
		gh.ci(head, int64(22+i), "failure", false)
		e.reconcile(r)
	}
	x := e.req(1)
	if len(gh.b().comments) != 2 || x.Stalled == "" {
		t.Fatalf("comments %d stalled %q", len(gh.b().comments), x.Stalled)
	}
	if !strings.HasPrefix(lastTo(e, adminID), "🛑 CI still failing on PR #5") || lastTo(e, clientID) != "Isme thoda aur time lagega, Harshit dekh raha hai." {
		t.Fatalf("admin %q client %q", lastTo(e, adminID), lastTo(e, clientID))
	}
}

func TestShipNeedsApprovalForBotFiles(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{}
	r := e.building(gh)
	gh.b().prs = []github.PR{openPR("aaa")}
	gh.b().files[5] = []string{"frontend/src/pages/X.tsx", ".github/workflows/ci.yml"}
	e.reconcile(r)
	gh.ci("aaa", 31, "success", true)
	gh.b().artifacts[31] = demoZip(t)
	e.reconcile(r)
	e.tg.batches = [][]json.RawMessage{{callbackUpdate(5, clientID, clientID, 5003, e.buttonData("🚀"))}}
	e.cycle(r)
	x := e.req(1)
	if x.State != "demo_sent" || !strings.Contains(x.Stalled, "needs /approve 1") || len(gh.b().merges) != 0 {
		t.Fatalf("not blocked: %+v", x)
	}
	if !strings.HasPrefix(lastTo(e, adminID), "⏸ Not shipped") {
		t.Fatalf("admin %q", lastTo(e, adminID))
	}
	e.tg.batches = [][]json.RawMessage{{update(6, adminID, "private", "/approve 1")}}
	e.cycle(r)
	if x := e.req(1); x.State != "releasing" || len(gh.b().merges) != 1 {
		t.Fatalf("after /approve: %+v merges %v", x, gh.b().merges)
	}
}

func TestPushAfterDemoAndChangeRequest(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{}
	r := e.building(gh)
	gh.b().prs = []github.PR{openPR("aaa")}
	e.reconcile(r)
	gh.ci("aaa", 41, "success", true)
	gh.b().artifacts[41] = demoZip(t)
	e.reconcile(r)
	ship := e.buttonData("🚀")

	// ✏️ then he says what to change: the agent sends it to Claude.
	e.tg.batches = [][]json.RawMessage{{callbackUpdate(5, clientID, clientID, 5003, e.buttonData("✏️"))}}
	e.cycle(r)
	if lastTo(e, clientID) != tapReplies["client"]["ship_change"] {
		t.Fatalf("client %q", lastTo(e, clientID))
	}
	e.ag.tools = []toolCall{{"request_changes", `{"request_id":1,"instruction_en":"Also bold the header.","client_quotes":["header bhi mota"]}`}}
	e.tg.batches = [][]json.RawMessage{{update(6, clientID, "private", "header bhi mota karo")}}
	e.cycle(r)
	if c := gh.b().comments; len(c) != 1 || !strings.HasPrefix(c[0].body, "@claude Also bold the header.\n\nThe client's words") {
		t.Fatalf("comment %+v / tool %q", c, e.ag.toolOut)
	}
	if e.req(1).State != "building" {
		t.Fatal("not back to building")
	}
	// Claude pushes: the old 🚀 is dead; the new head gets its own demo.
	gh.b().prs[0].Head.SHA = "bbb"
	e.reconcile(r)
	e.tg.batches = [][]json.RawMessage{{callbackUpdate(7, clientID, clientID, 5003, ship)}}
	e.cycle(r)
	if len(gh.b().merges) != 0 || e.tg.answered[len(e.tg.answered)-1].Text != tapReplies["client"]["stale"] {
		t.Fatal("old 🚀 shipped")
	}
	gh.ci("bbb", 42, "success", true)
	gh.b().artifacts[42] = demoZip(t)
	e.reconcile(r)
	if x := e.req(1); x.State != "demo_sent" || x.HeadSHA != "bbb" {
		t.Fatalf("%+v", x)
	}
}

func TestHandMergeIsTaggedAndReleased(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{}
	r := e.building(gh)
	gh.b().prs = []github.PR{openPR("aaa")}
	e.reconcile(r)
	// Harshit merges on GitHub.
	gh.b().prs[0].State = "closed"
	gh.b().prs[0].MergedAt = time.Unix(1_800_000_000, 0)
	gh.b().prs[0].MergeCommitSHA = "handmerge"
	e.reconcile(r)
	x := e.req(1)
	if x.State != "releasing" || x.Tag != "v0.0.1" || gh.b().tagged["v0.0.1"] != "handmerge" {
		t.Fatalf("%+v tags %v", x, gh.b().tagged)
	}
	if !strings.HasPrefix(lastTo(e, clientID), "Harshit ne ye kaam pakka kar diya") || !strings.HasPrefix(lastTo(e, adminID), "🚢 You merged PR #5 by hand") {
		t.Fatalf("client %q admin %q", lastTo(e, clientID), lastTo(e, adminID))
	}
	e.reconcile(r) // no second tag
	if len(gh.b().tagged) != 1 {
		t.Fatalf("tags %v", gh.b().tagged)
	}
}

func TestNoPRStallsOnce(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{}
	r := e.building(gh)
	e.now = e.now.Add(NoPRAfter + time.Minute)
	e.reconcile(r)
	e.reconcile(r)
	n := 0
	for _, s := range e.sentTo(adminID) {
		if strings.HasPrefix(s, "⏳ No PR yet") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("stall notes %d: %q", n, e.sentTo(adminID))
	}
	gh.b().prs = []github.PR{openPR("aaa")}
	e.reconcile(r)
	if x := e.req(1); x.Stalled != "" || x.PRNumber != 5 {
		t.Fatalf("stall not cleared: %+v", x)
	}
}

func TestLinksIssue(t *testing.T) {
	for body, want := range map[string]bool{
		"Closes #100": true, "fixes #100\nmore": true, "Resolves: #100": true, "Closes #1000": false, "see #100": false, "closes #10": false,
	} {
		if got := linksIssue(body, 100); got != want {
			t.Errorf("linksIssue(%q) = %v", body, got)
		}
	}
}
