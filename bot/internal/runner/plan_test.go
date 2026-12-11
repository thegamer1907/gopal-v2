package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/thegamer1907/gopal-v2/bot/internal/github"
	"github.com/thegamer1907/gopal-v2/bot/internal/lifecycle"
	"github.com/thegamer1907/gopal-v2/bot/internal/speech"
)

// Request #2 on prod (issue #10 → PR #11, 2026-12-10) added a column and settled three
// interpretation questions without Harshit, and was shipped on the client's 🚀. These
// tests pin the fix: Claude's plan reaches Harshit before the build, and a PR changing
// migrations without Harshit's approval never reaches the client.

const reminderPlan = "Plan below.\n\n<!-- gopal-bot:plan -->\n```json\n" + `{
  "summary": "Add customers.reminder_days and use it on the Dashboard card.",
  "schema_change": {"needed": true, "migration_sql": "ALTER TABLE customers ADD COLUMN reminder_days INTEGER;", "why": "Per-customer reminder days."},
  "questions": [
    {"question": "Due once days since the last order are more than N, or at least N?", "options": ["More than N", "At least N"], "recommended": 1},
    {"question": "Which order counts?", "options": ["Latest order", "Latest delivered order"], "recommended": null}
  ]
}` + "\n```"

func replyUpdate(id, from int64, text string, replyTo int64) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(
		`{"update_id":%d,"message":{"message_id":%d,"from":{"id":%d},"chat":{"id":%d,"type":"private"},"text":%q,"reply_to_message":{"message_id":%d,"chat":{"id":%d,"type":"private"}}}}`,
		id, id*10, from, from, text, replyTo, from))
}

// planButtons are the plan item messages sent to Harshit, with their Telegram message
// IDs (the fake numbers SendButtons messages 5001, 5002, …).
func (e *env) planButtons() (msgs []SendButtonsJob, ids []int64) {
	for i, b := range e.tg.buttons {
		if b.ChatID == adminID && (strings.HasPrefix(b.Text, "🗄") || strings.HasPrefix(b.Text, "❓")) {
			msgs = append(msgs, b)
			ids = append(ids, int64(5001+i))
		}
	}
	return msgs, ids
}

func (e *env) tap(r *Runner, updateID, from int64, data string) {
	e.t.Helper()
	e.tg.batches = [][]json.RawMessage{{callbackUpdate(updateID, from, from, 6000+updateID, data)}}
	e.cycle(r)
}

func TestPlanQuestionsGoToHarshitBeforeTheBuild(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{}
	r := e.planning(gh)

	e.reconcile(r) // no plan yet: nothing happens
	if e.req(1).State != "planning" || len(gh.b().comments) != 0 {
		t.Fatalf("before the plan: %+v", e.req(1))
	}
	gh.claude(100, "Working on the plan…") // Claude's progress comment: not a plan
	gh.claude(100, reminderPlan)
	e.reconcile(r)

	if x := e.req(1); x.State != "awaiting_harshit" || x.SchemaApproved {
		t.Fatalf("after the plan: %+v", x)
	}
	if len(gh.b().comments) != 0 {
		t.Fatalf("Claude was told something before Harshit answered: %+v", gh.b().comments)
	}
	admin := strings.Join(e.sentTo(adminID), "\n")
	if !strings.Contains(admin, "🧭 Claude's plan for request #1") || !strings.Contains(admin, "Add customers.reminder_days") {
		t.Fatalf("admin header %q", admin)
	}
	msgs, ids := e.planButtons()
	if len(msgs) != 3 || !strings.Contains(msgs[0].Text, "ALTER TABLE customers ADD COLUMN reminder_days") ||
		msgs[0].Rows[0][0].Text != "✅ Approve" ||
		!strings.HasPrefix(msgs[1].Text, "❓ Q1. Due once") || !strings.Contains(msgs[1].Text, "2. At least N (Claude's pick)") ||
		len(msgs[1].Rows[0]) != 2 || msgs[1].Rows[0][1].Text != "2 ⭐" ||
		!strings.HasPrefix(msgs[2].Text, "❓ Q2. Which order counts?") {
		t.Fatalf("plan messages %+v", msgs)
	}
	if got := lastTo(e, clientID); got != "Ek-do cheezein Harshit se confirm kar raha hoon, phir kaam aage badhega." {
		t.Fatalf("client told %q", got)
	}
	e.reconcile(r) // nothing more while waiting
	if _, ids2 := e.planButtons(); len(ids2) != 3 {
		t.Fatal("plan asked twice")
	}

	// The client can't answer Harshit's questions.
	e.tap(r, 10, clientID, msgs[1].Rows[0][0].Data)
	if e.req(1).State != "awaiting_harshit" {
		t.Fatal("client's tap answered a plan question")
	}
	// ✅ the schema change, then option 2 on Q1.
	e.tap(r, 11, adminID, msgs[0].Rows[0][0].Data)
	e.tap(r, 12, adminID, msgs[1].Rows[0][1].Data)
	if got := lastTo(e, adminID); got != "Noted for Q1: At least N\n1 left." {
		t.Fatalf("ack %q", got)
	}
	if len(gh.b().comments) != 0 || e.req(1).State != "awaiting_harshit" {
		t.Fatal("built before every question was answered")
	}
	// Q2 in Harshit's own words, by replying to its message: that starts the build.
	e.tg.batches = [][]json.RawMessage{{replyUpdate(13, adminID, "Latest order, delivered or not", ids[2])}}
	e.cycle(r)
	if len(e.ag.turns) != 1 { // only the intake turn that proposed the spec; the reply isn't an agent turn
		t.Fatalf("reply went to the agent: %d turns", len(e.ag.turns))
	}
	x := e.req(1)
	if x.State != "building" || !x.SchemaApproved {
		t.Fatalf("after answers: %+v", x)
	}
	c := gh.b().comments
	if len(c) != 1 || c[0].number != 100 {
		t.Fatalf("build comments %+v", c)
	}
	for _, want := range []string{
		"@claude build\n",
		"**Database change: approved as proposed.**",
		"ALTER TABLE customers ADD COLUMN reminder_days INTEGER;",
		"**Q1. Due once days since the last order are more than N, or at least N?**\n  → At least N\n",
		"**Q2. Which order counts?**\n  → Latest order, delivered or not (Harshit's own words)",
		"Don't make any database change beyond what is approved above.",
	} {
		if !strings.Contains(c[0].body, want) {
			t.Errorf("build comment lacks %q:\n%s", want, c[0].body)
		}
	}
	if !strings.Contains(lastTo(e, adminID), "All answered. Claude is building request #1 now.") {
		t.Fatalf("admin %q", lastTo(e, adminID))
	}
	if got := lastTo(e, clientID); !strings.HasPrefix(got, "Harshit ne confirm kar diya") {
		t.Fatalf("client %q", got)
	}

	// A late reply is refused, and nothing is sent to Claude again.
	e.tg.batches = [][]json.RawMessage{{replyUpdate(14, adminID, "actually delivered only", ids[2])}}
	e.cycle(r)
	e.reconcile(r)
	if got := lastTo(e, adminID); !strings.HasPrefix(got, "That question is closed") || len(gh.b().comments) != 1 {
		t.Fatalf("late reply: %q, comments %d", got, len(gh.b().comments))
	}
}

func TestPlanFromSomeoneElseIsIgnored(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{}
	r := e.planning(gh)
	gh.b().post(100, "stranger", "User", emptyPlan)
	gh.b().post(100, "other-app[bot]", "Bot", emptyPlan)
	e.reconcile(r)
	if x := e.req(1); x.State != "planning" || x.PlanCommentID != 0 || len(gh.b().comments) != 0 {
		t.Fatalf("a stranger's plan was used: %+v %+v", x, gh.b().comments)
	}
}

func TestEmptyPlanBuildsAtOnce(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{}
	r := e.planning(gh)
	gh.claude(100, emptyPlan)
	e.reconcile(r)
	e.reconcile(r)
	c := gh.b().comments
	if e.req(1).State != "building" || len(c) != 1 || c[0].number != 100 ||
		!strings.HasPrefix(c[0].body, "@claude build\n\nYour plan for #100 has no database change and no open questions") {
		t.Fatalf("%+v %+v", e.req(1), c)
	}
	if _, ids := e.planButtons(); len(ids) != 0 {
		t.Fatal("Harshit asked about an empty plan")
	}
	if !strings.Contains(lastTo(e, adminID), "no database change and no questions, so it's building now") {
		t.Fatalf("admin %q", lastTo(e, adminID))
	}
}

func TestBadPlanAsksClaudeOnceThenHarshit(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{}
	r := e.planning(gh)
	gh.claude(100, lifecycle.PlanMarker+"\n```json\n{\"summary\": \"x\", \"oops\": 1}\n```")
	e.reconcile(r)
	c := gh.b().comments
	if len(c) != 1 || !strings.HasPrefix(c[0].body, "@claude plan\n\nYour plan comment") || e.req(1).State != "planning" {
		t.Fatalf("first bad plan: %+v %+v", c, e.req(1))
	}
	e.reconcile(r) // the same comment isn't read twice
	gh.claude(100, lifecycle.PlanMarker+"\nstill no json")
	e.reconcile(r)
	if x := e.req(1); len(gh.b().comments) != 1 || x.Stalled == "" {
		t.Fatalf("second bad plan: %+v comments %d", x, len(gh.b().comments))
	}
	if !strings.Contains(lastTo(e, adminID), "still can't be read") {
		t.Fatalf("admin %q", lastTo(e, adminID))
	}
}

func TestNoPlanAfterAnHourTellsHarshit(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{}
	r := e.planning(gh)
	e.now = e.now.Add(NoPlanAfter + 1)
	e.reconcile(r)
	if x := e.req(1); x.Stalled != "no plan from Claude yet" || !strings.HasPrefix(lastTo(e, adminID), "⏳ No plan yet from Claude") {
		t.Fatalf("%+v %q", x, lastTo(e, adminID))
	}
	// The plan arriving late clears it.
	gh.claude(100, emptyPlan)
	e.reconcile(r)
	if x := e.req(1); x.State != "building" || x.Stalled != "" {
		t.Fatalf("%+v", x)
	}
}

func TestVoiceReplyAnswersAPlanQuestion(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{}
	r := e.planning(gh)
	r.Voice = &speech.Service{STT: &fakeSTT{texts: map[string]string{"OGG:v1": "latest order only"}}, TTS: &fakeTTS{}, Audio: fakeAudio{}}
	plan := strings.Replace(reminderPlan, `"needed": true, "migration_sql": "ALTER TABLE customers ADD COLUMN reminder_days INTEGER;", "why": "Per-customer reminder days."`,
		`"needed": false, "migration_sql": "", "why": ""`, 1)
	gh.claude(100, plan)
	e.reconcile(r)
	msgs, ids := e.planButtons()
	if len(msgs) != 2 {
		t.Fatalf("plan messages %+v", msgs)
	}
	e.tap(r, 20, adminID, msgs[0].Rows[0][0].Data)
	voice := strings.Replace(string(voiceUpdate(21, adminID, "v1", 3)), `"voice":`, fmt.Sprintf(`"reply_to_message":{"message_id":%d,"chat":{"id":%d,"type":"private"}},"voice":`, ids[1], adminID), 1)
	e.tg.batches = [][]json.RawMessage{{json.RawMessage(voice)}}
	e.cycle(r)
	e.drain(r)
	c := gh.b().comments
	if e.req(1).State != "building" || len(c) != 1 || !strings.Contains(c[0].body, "→ latest order only (Harshit's own words)") {
		t.Fatalf("%+v %+v", e.req(1), c)
	}
	// No schema change was planned, so none is approved.
	if e.req(1).SchemaApproved {
		t.Fatal("schema approved without a schema item")
	}
}

// demoBuild takes a building request to a green CI run with a demo on head "aaa", with
// the PR changing files.
func (e *env) demoBuild(gh *fakeIssues, r *Runner, files ...string) {
	e.t.Helper()
	gh.b().prs = []github.PR{openPR("aaa")}
	gh.b().files[5] = files
	gh.b().patches[5] = map[string]string{"internal/db/migrate.go": "+\t{17, `ALTER TABLE customers ADD COLUMN reminder_days INTEGER;`},"}
	gh.b().artifacts[77] = demoZip(e.t)
	gh.ci("aaa", 77, "success", true)
	gh.b().artifacts[77] = demoZip(e.t)
	e.reconcile(r) // finds the PR
	e.reconcile(r) // CI is green: demo, or hold
}

// The request #2 replay: the plan said nothing about the database, the PR adds a
// migration anyway. The client sees nothing until Harshit's /approve.
func TestSchemaChangeWithoutApprovalHoldsTheDemo(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{}
	r := e.building(gh)
	clientBefore := len(e.sentTo(clientID))
	e.demoBuild(gh, r, "internal/db/migrate.go", "frontend/src/pages/Customers.tsx")

	x := e.req(1)
	if x.State != "building" || x.Stalled != lifecycle.SchemaHoldReason {
		t.Fatalf("held request %+v", x)
	}
	for _, a := range e.tg.albums {
		if a.chatID == clientID {
			t.Fatal("the client got demo photos")
		}
	}
	if len(e.sentTo(clientID)) != clientBefore {
		t.Fatalf("client told %q", e.sentTo(clientID)[clientBefore:])
	}
	note := lastTo(e, adminID)
	for _, want := range []string{"🗄 Demo held: PR #5 for request #1", "internal/db/migrate.go", "ADD COLUMN reminder_days", "For Harshit:\n- tests added", "/approve 1 sends the demo"} {
		if !strings.Contains(note, want) {
			t.Errorf("hold note lacks %q:\n%s", want, note)
		}
	}
	held := len(e.sentTo(adminID))
	e.reconcile(r)
	if len(e.sentTo(adminID)) != held {
		t.Fatal("hold note sent twice for the same head")
	}

	// /approve releases it: the demo goes out, and Harshit's copy carries the PR's notes.
	e.tg.batches = [][]json.RawMessage{{update(30, adminID, "private", "/approve 1")}}
	e.cycle(r)
	e.reconcile(r)
	if x := e.req(1); x.State != "demo_sent" || x.Stalled != "" {
		t.Fatalf("after /approve %+v", x)
	}
	if !strings.Contains(strings.Join(e.sentTo(clientID), "\n"), "Aapka kaam taiyaar hai") {
		t.Fatalf("client %q", e.sentTo(clientID))
	}
	if !strings.Contains(strings.Join(e.sentTo(adminID), "\n"), "📸 Demo sent to the client") ||
		!strings.Contains(lastTo(e, adminID), "For Harshit:\n- tests added") {
		t.Fatalf("admin %q", e.sentTo(adminID))
	}
}

func TestApprovedSchemaChangeDemosNormally(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{}
	r := e.planning(gh)
	schemaOnly := lifecycle.PlanMarker + "\n```json\n" + `{"summary": "Add customers.reminder_days.",
  "schema_change": {"needed": true, "migration_sql": "ALTER TABLE customers ADD COLUMN reminder_days INTEGER;", "why": ""},
  "questions": []}` + "\n```"
	gh.claude(100, schemaOnly)
	e.reconcile(r)
	msgs, _ := e.planButtons()
	if len(msgs) != 1 {
		t.Fatalf("plan messages %+v", msgs)
	}
	e.tap(r, 40, adminID, msgs[0].Rows[0][0].Data)
	if x := e.req(1); x.State != "building" || !x.SchemaApproved {
		t.Fatalf("%+v", x)
	}
	e.demoBuild(gh, r, "internal/db/migrate.go")
	if x := e.req(1); x.State != "demo_sent" || x.Stalled != "" {
		t.Fatalf("approved schema change was held: %+v", x)
	}
}

func TestShipGuardRefusesUnapprovedSchemaChange(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{}
	r := e.building(gh)
	pr := openPR("aaa")
	gh.b().prs = []github.PR{pr}
	gh.b().files[5] = []string{"internal/db/migrate.go"}
	gh.ci("aaa", 77, "success", false)
	req := e.req(1)
	reason, toBuilding, err := r.shipGuards(context.Background(), req, pr, "aaa")
	if err != nil || toBuilding || !strings.Contains(reason, "changes the database (internal/db/migrate.go)") || !strings.Contains(reason, "/approve 1") {
		t.Fatalf("%q %v %v", reason, toBuilding, err)
	}
	req.AdminApprovedSHA = "aaa"
	if reason, _, _ := r.shipGuards(context.Background(), req, pr, "aaa"); reason != "" {
		t.Fatalf("approved head refused: %q", reason)
	}
	req.AdminApprovedSHA, req.SchemaApproved = "", true
	if reason, _, _ := r.shipGuards(context.Background(), req, pr, "aaa"); reason != "" {
		t.Fatalf("approved plan refused: %q", reason)
	}
}

func TestBuildCommentGoesToThePROnceThereIsOne(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{}
	r := e.building(gh)
	gh.b().prs = []github.PR{openPR("aaa")}
	e.reconcile(r)
	// Mid-build, Claude stops with a new question.
	gh.claude(100, strings.Replace(emptyPlan, `"questions":[]`, `"questions":[{"question":"A or B?","options":["A","B"]}]`, 1))
	e.reconcile(r)
	msgs, _ := e.planButtons()
	if e.req(1).State != "awaiting_harshit" || len(msgs) != 1 {
		t.Fatalf("%+v %+v", e.req(1), msgs)
	}
	e.tap(r, 50, adminID, msgs[0].Rows[0][1].Data)
	c := gh.b().comments
	if e.req(1).State != "building" || len(c) != 1 || c[0].number != 5 || !strings.Contains(c[0].body, "→ B\n") {
		t.Fatalf("%+v %+v", e.req(1), c)
	}
}

func TestReadablePlanWinsOverAQuotedMarker(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{}
	r := e.planning(gh)
	gh.claude(100, "- [x] Posted the plan ("+lifecycle.PlanMarker+")") // progress comment quoting the marker
	gh.claude(100, emptyPlan)
	gh.claude(100, "- [x] Done, waiting for Harshit "+lifecycle.PlanMarker)
	e.reconcile(r)
	e.reconcile(r) // the later progress comment isn't read as a new, bad plan
	c := gh.b().comments
	if e.req(1).State != "building" || len(c) != 1 || !strings.HasPrefix(c[0].body, "@claude build") {
		t.Fatalf("%+v %+v", e.req(1), c)
	}
}

const notesPlan = "<!-- gopal-bot:plan -->\n```json\n" + `{
  "summary": "Add customers.notes and a Notes box.",
  "schema_change": {"needed": true, "migration_sql": "ALTER TABLE customers ADD COLUMN notes TEXT NOT NULL DEFAULT '';", "why": "Store notes."},
  "questions": [{"question": "Notes typed on v0.15.6 would be deleted. Drop or archive?", "options": ["Drop", "Archive"], "recommended": 0}],
  "assumptions": ["NOT NULL DEFAULT '' like the other text columns", "Multi-line box like Address", "Column not sortable"]
}` + "\n```"

// Tuning (2026-12-11): Claude's own calls are shown, not asked; a reply to the header
// overrides them in the build comment; Harshit sees how often he took Claude's pick.
func TestPlanAssumptionsShownAndHeaderReplyIsANote(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{}
	r := e.planning(gh)
	gh.claude(100, notesPlan)
	e.reconcile(r)

	msgs, _ := e.planButtons()
	if len(msgs) != 2 { // the schema change and the one real question; assumptions get no buttons
		t.Fatalf("plan messages %+v", msgs)
	}
	header, headerID := "", int64(0)
	for i, s := range e.tg.sent {
		if s.ChatID == adminID && strings.HasPrefix(s.Text, "🧭 Claude's plan") {
			header, headerID = s.Text, int64(1001+i)
		}
	}
	for _, want := range []string{"Claude decided these itself (not blocking):\n• NOT NULL DEFAULT '' like the other text columns\n• Multi-line box like Address\n• Column not sortable",
		"reply to this message first"} {
		if !strings.Contains(header, want) {
			t.Fatalf("header lacks %q:\n%s", want, header)
		}
	}
	if e.req(1).PlanHeaderMsg != headerID {
		t.Fatalf("header message %d, want %d", e.req(1).PlanHeaderMsg, headerID)
	}

	// Harshit overrides one of Claude's calls by replying to the header: no agent turn.
	turns := len(e.ag.turns)
	e.tg.batches = [][]json.RawMessage{{replyUpdate(60, adminID, "Make the Notes column sortable", headerID)}}
	e.cycle(r)
	if len(e.ag.turns) != turns || lastTo(e, adminID) != "Noted: it goes to Claude with your answers." {
		t.Fatalf("header reply: turns %d→%d, ack %q", turns, len(e.ag.turns), lastTo(e, adminID))
	}
	e.tap(r, 61, adminID, msgs[0].Rows[0][0].Data) // ✅ schema
	e.tap(r, 62, adminID, msgs[1].Rows[0][1].Data) // "Archive", not Claude's pick
	if got := lastTo(e, adminID); !strings.HasSuffix(got, "You went with Claude's pick on 0 of 1 question(s).") {
		t.Fatalf("done message %q", got)
	}
	c := gh.b().comments
	if len(c) != 1 {
		t.Fatalf("comments %+v", c)
	}
	for _, want := range []string{"as your plan comment on the issue describes (including its assumptions)",
		"**Harshit's notes** (these override your plan's assumptions where they differ):\n> Make the Notes column sortable\n",
		"→ Archive\n"} {
		if !strings.Contains(c[0].body, want) {
			t.Errorf("build comment lacks %q:\n%s", want, c[0].body)
		}
	}
	// Too late now.
	e.tg.batches = [][]json.RawMessage{{replyUpdate(63, adminID, "and bold", headerID)}}
	e.cycle(r)
	if !strings.HasPrefix(lastTo(e, adminID), "That plan is closed") {
		t.Fatalf("late note: %q", lastTo(e, adminID))
	}
}

func TestPlanWithOnlyAssumptionsBuildsAndShowsThem(t *testing.T) {
	e := newEnv(t)
	gh := &fakeIssues{}
	r := e.planning(gh)
	gh.claude(100, strings.Replace(emptyPlan, `"questions":[]`, `"questions":[],"assumptions":["Bold like the header row"]`, 1))
	e.reconcile(r)
	if e.req(1).State != "building" || len(gh.b().comments) != 1 {
		t.Fatalf("%+v %+v", e.req(1), gh.b().comments)
	}
	if !strings.Contains(lastTo(e, adminID), "Claude decided these itself (not blocking):\n• Bold like the header row") {
		t.Fatalf("admin %q", lastTo(e, adminID))
	}
}
