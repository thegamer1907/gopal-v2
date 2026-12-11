package lifecycle

import (
	"errors"
	"strings"
	"testing"
)

const goodPlan = "Here's my plan.\n\n" + PlanMarker + "\n```json\n" + `{
  "summary": "Add a reminder_days column and use it on the Dashboard card.",
  "schema_change": {"needed": true, "migration_sql": "ALTER TABLE customers ADD COLUMN reminder_days INTEGER;", "why": "Per-customer reminder days."},
  "questions": [
    {"question": "Due when days since last order are more than N, or at least N?", "options": ["More than N (spec text)", "At least N (spec example)"], "recommended": 1},
    {"question": "Which order counts?", "options": ["Latest order", "Latest delivered order"], "recommended": null}
  ]
}` + "\n```\n"

func TestParsePlan(t *testing.T) {
	p, ok, err := ParsePlan(goodPlan)
	if !ok || err != nil {
		t.Fatalf("good plan: %v %v", ok, err)
	}
	if !p.Schema.Needed || len(p.Questions) != 2 || p.Items() != 3 || *p.Questions[0].Recommended != 1 || p.Questions[1].Recommended != nil {
		t.Fatalf("parsed %+v", p)
	}
	if _, ok, _ := ParsePlan("Working on it… I'll post my plan next."); ok {
		t.Fatal("a comment without the marker is not a plan")
	}
	for name, body := range map[string]string{
		"no json":        PlanMarker + "\nno block",
		"bad json":       PlanMarker + "\n```json\n{\"summary\": \n```",
		"unknown field":  PlanMarker + "\n```json\n{\"summary\":\"s\",\"schema_change\":{\"needed\":false},\"questions\":[],\"extra\":1}\n```",
		"no summary":     PlanMarker + "\n```json\n{\"summary\":\"\",\"schema_change\":{\"needed\":false},\"questions\":[]}\n```",
		"schema no sql":  PlanMarker + "\n```json\n{\"summary\":\"s\",\"schema_change\":{\"needed\":true},\"questions\":[]}\n```",
		"sql not needed": PlanMarker + "\n```json\n{\"summary\":\"s\",\"schema_change\":{\"needed\":false,\"migration_sql\":\"ALTER…\"},\"questions\":[]}\n```",
		"one option":     PlanMarker + "\n```json\n{\"summary\":\"s\",\"schema_change\":{\"needed\":false},\"questions\":[{\"question\":\"q\",\"options\":[\"a\"]}]}\n```",
		"empty option":   PlanMarker + "\n```json\n{\"summary\":\"s\",\"schema_change\":{\"needed\":false},\"questions\":[{\"question\":\"q\",\"options\":[\"a\",\" \"]}]}\n```",
		"bad recommend":  PlanMarker + "\n```json\n{\"summary\":\"s\",\"schema_change\":{\"needed\":false},\"questions\":[{\"question\":\"q\",\"options\":[\"a\",\"b\"],\"recommended\":2}]}\n```",
		"empty question": PlanMarker + "\n```json\n{\"summary\":\"s\",\"schema_change\":{\"needed\":false},\"questions\":[{\"question\":\"\",\"options\":[\"a\",\"b\"]}]}\n```",
	} {
		if _, ok, err := ParsePlan(body); !ok || err == nil {
			t.Errorf("%s: ok=%v err=%v, want a plan with an error", name, ok, err)
		}
	}
	many := PlanMarker + "\n```json\n{\"summary\":\"s\",\"schema_change\":{\"needed\":false},\"questions\":[" +
		strings.Repeat(`{"question":"q","options":["a","b"]},`, MaxPlanQuestions) + `{"question":"q","options":["a","b"]}]}` + "\n```"
	if _, _, err := ParsePlan(many); err == nil {
		t.Errorf("%d questions accepted", MaxPlanQuestions+1)
	}
}

// planning returns dad's request after ✅, waiting for Claude's plan.
func (f *fx) planning(title string) int64 {
	f.t.Helper()
	_, b := f.proposed(title)
	res, err := f.e.Tap(ctx, f.q, b["spec_ok"], f.dad, "client")
	if err != nil || res.Request.State != "planning" {
		f.t.Fatalf("planning: %+v %v", res, err)
	}
	return res.Request.ID
}

func TestPlanWithItemsWaitsForHarshit(t *testing.T) {
	f := setup(t)
	id := f.planning("Reminder days")
	p, _, _ := ParsePlan(goodPlan)
	out, err := f.e.PlanReceived(ctx, f.q, id, 50, p)
	if err != nil || out.Build || out.Request.State != "awaiting_harshit" || out.Request.PlanCommentID != 50 || len(out.Prompts) != 3 {
		t.Fatalf("%+v %v", out, err)
	}
	schema, q1, q2 := out.Prompts[0], out.Prompts[1], out.Prompts[2]
	if schema.Item.Kind != "schema" || len(schema.Tokens) != 1 || !strings.Contains(schema.Item.Text, "ALTER TABLE customers") ||
		q1.Item.Kind != "question" || len(q1.Tokens) != 2 || q1.Item.Recommended != 1 || q2.Item.Recommended != -1 {
		t.Fatalf("prompts %+v", out.Prompts)
	}
	// The same comment again is ignored.
	if _, err := f.e.PlanReceived(ctx, f.q, id, 50, p); !isRejection(err) {
		t.Fatalf("same plan twice: %v", err)
	}
	// The slot stays taken: a second confirmed request queues.
	if _, b2 := f.proposed("Other"); true {
		if res, _ := f.e.Tap(ctx, f.q, b2["spec_ok"], f.dad, "client"); res.Request.State != "queued" {
			t.Fatalf("second request %s", res.Request.State)
		}
	}

	// Only Harshit answers: the client's tap changes nothing.
	if _, err := f.e.Tap(ctx, f.q, q1.Tokens[1], f.dad, "client"); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("client tap: %v", err)
	}
	// ✅ on the schema change.
	res, err := f.e.Tap(ctx, f.q, schema.Tokens[0], f.son, "admin")
	if err != nil || res.Plan == nil || res.Plan.Done || !res.Plan.Item.Approved || res.Request.State != "awaiting_harshit" {
		t.Fatalf("schema tap: %+v %v", res, err)
	}
	// Option 2 on Q1; the other option's button is used up, Q2's still work.
	res, err = f.e.Tap(ctx, f.q, q1.Tokens[1], f.son, "admin")
	if err != nil || res.Plan.Item.Answer != "At least N (spec example)" || res.Plan.Done {
		t.Fatalf("q1 tap: %+v %v", res.Plan, err)
	}
	if _, err := f.e.Tap(ctx, f.q, q1.Tokens[0], f.son, "admin"); !errors.Is(err, ErrStaleButton) {
		t.Fatalf("q1 other option: %v", err)
	}
	// His own words on Q2: the last answer starts the build.
	pa, err := f.e.AnswerPlan(ctx, f.q, q2.Item.ID, "  Latest order, delivered or not  ", false, "admin")
	if err != nil || !pa.Done || pa.Request.State != "building" || !pa.Request.SchemaApproved || len(pa.Items) != 3 ||
		pa.Item.Answer != "Latest order, delivered or not" {
		t.Fatalf("q2: %+v %v", pa, err)
	}
	// Closed now.
	if _, err := f.e.AnswerPlan(ctx, f.q, q2.Item.ID, "changed my mind", false, "admin"); !isRejection(err) {
		t.Fatalf("answer after build: %v", err)
	}
	if _, err := f.e.Tap(ctx, f.q, q2.Tokens[0], f.son, "admin"); !errors.Is(err, ErrStaleButton) {
		t.Fatalf("q2 button after build: %v", err)
	}
}

func TestPlanAnswerReplacesAndSchemaReplyIsNotApproval(t *testing.T) {
	f := setup(t)
	id := f.planning("T")
	p, _, _ := ParsePlan(goodPlan)
	out, _ := f.e.PlanReceived(ctx, f.q, id, 50, p)
	schema, q1, q2 := out.Prompts[0].Item, out.Prompts[1].Item, out.Prompts[2].Item
	f.e.AnswerPlan(ctx, f.q, q1.ID, "first", false, "admin")
	if pa, _ := f.e.AnswerPlan(ctx, f.q, q1.ID, "second", false, "admin"); pa.Item.Answer != "second" || pa.Done {
		t.Fatalf("re-answer %+v", pa)
	}
	f.e.AnswerPlan(ctx, f.q, q2.ID, "latest", false, "admin")
	// A typed reply on the schema change is an instruction, not a ✅: the PR's migration
	// will be held for /approve.
	pa, err := f.e.AnswerPlan(ctx, f.q, schema.ID, "Use a settings row instead", false, "admin")
	if err != nil || !pa.Done || pa.Request.SchemaApproved || pa.Item.Approved {
		t.Fatalf("%+v %v", pa, err)
	}
}

func TestEmptyPlanBuildsAndLaterPlanWaits(t *testing.T) {
	f := setup(t)
	id := f.planning("T")
	out, err := f.e.PlanReceived(ctx, f.q, id, 10, Plan{Summary: "easy"})
	if err != nil || !out.Build || out.Request.State != "building" || len(out.Prompts) != 0 {
		t.Fatalf("%+v %v", out, err)
	}
	// Mid-build, Claude hits a question and posts a new plan.
	p := Plan{Summary: "found one", Questions: []PlanQuestion{{Question: "A or B?", Options: []string{"A", "B"}}}}
	out, err = f.e.PlanReceived(ctx, f.q, id, 20, p)
	if err != nil || out.Build || out.Request.State != "awaiting_harshit" || len(out.Prompts) != 1 {
		t.Fatalf("%+v %v", out, err)
	}
	// An older comment can't sneak in.
	if _, err := f.e.PlanReceived(ctx, f.q, id, 15, Plan{Summary: "old"}); !isRejection(err) {
		t.Fatalf("older plan: %v", err)
	}
	// Answering it goes back to building; an earlier ✅ is untouched (no schema item).
	pa, err := f.e.AnswerPlan(ctx, f.q, out.Prompts[0].Item.ID, "B", false, "admin")
	if err != nil || !pa.Done || pa.Request.State != "building" {
		t.Fatalf("%+v %v", pa, err)
	}
}

func TestCancelWhileAwaitingHarshitFreesTheSlot(t *testing.T) {
	f := setup(t)
	id := f.planning("T")
	p, _, _ := ParsePlan(goodPlan)
	out, _ := f.e.PlanReceived(ctx, f.q, id, 50, p)
	_, b2 := f.proposed("Next")
	f.e.Tap(ctx, f.q, b2["spec_ok"], f.dad, "client")
	req, next, err := f.e.Close(ctx, f.q, id, "cancelled", "admin")
	if err != nil || req.State != "cancelled" || next == nil || next.State != "planning" {
		t.Fatalf("%+v %+v %v", req, next, err)
	}
	if _, err := f.e.Tap(ctx, f.q, out.Prompts[1].Tokens[0], f.son, "admin"); !errors.Is(err, ErrStaleButton) {
		t.Fatalf("answer after cancel: %v", err)
	}
}

func TestApproveLiftsSchemaHold(t *testing.T) {
	f := setup(t)
	id := f.building("T")
	f.e.TrackPR(ctx, f.q, id, 7, "u7", "aaa")
	if err := f.e.Stall(ctx, f.q, id, SchemaHoldReason); err != nil {
		t.Fatal(err)
	}
	req, err := f.e.Approve(ctx, f.q, id)
	if err != nil || req.Stalled != "" || req.AdminApprovedSHA != "aaa" {
		t.Fatalf("%+v %v", req, err)
	}
	// Any other stall stays: /approve doesn't fix failing CI.
	f.e.Stall(ctx, f.q, id, "CI still failing")
	if req, _ := f.e.Approve(ctx, f.q, id); req.Stalled != "CI still failing" {
		t.Fatalf("other stall cleared: %+v", req)
	}
}

func TestPlanAssumptionsAndNotes(t *testing.T) {
	body := PlanMarker + "\n```json\n" + `{"summary":"s","schema_change":{"needed":false,"migration_sql":"","why":""},
	  "questions":[{"question":"A or B?","options":["A","B"],"recommended":0}],
	  "assumptions":["  Notes use a textarea like Address  ","Not sortable"]}` + "\n```"
	p, ok, err := ParsePlan(body)
	if !ok || err != nil || len(p.Assumptions) != 2 || p.Assumptions[0] != "Notes use a textarea like Address" || p.Items() != 1 {
		t.Fatalf("%+v %v %v", p, ok, err)
	}
	if _, _, err := ParsePlan(strings.Replace(body, `"Not sortable"`, `" "`, 1)); err == nil {
		t.Fatal("empty assumption accepted")
	}
	// Assumptions alone don't make Harshit answer anything.
	f := setup(t)
	id := f.planning("T")
	if out, _ := f.e.PlanReceived(ctx, f.q, id, 5, Plan{Summary: "s", Assumptions: []string{"x"}}); !out.Build {
		t.Fatalf("assumptions blocked the build: %+v", out)
	}

	// Notes: only while the plan waits for answers; they add up; a new plan clears them.
	f = setup(t)
	id2 := f.building("U")
	if _, err := f.e.AddPlanNote(ctx, f.q, id2, "use B", "admin"); !isRejection(err) {
		t.Fatalf("note while building: %v", err)
	}
	out, _ := f.e.PlanReceived(ctx, f.q, id2, 950, p)
	f.e.AddPlanNote(ctx, f.q, id2, "Make it sortable after all", "admin")
	req, err := f.e.AddPlanNote(ctx, f.q, id2, "  and bold  ", "admin")
	if err != nil || req.PlanNotes != "Make it sortable after all\nand bold" {
		t.Fatalf("%+v %v", req, err)
	}
	pa, _ := f.e.AnswerPlan(ctx, f.q, out.Prompts[0].Item.ID, "A", false, "admin")
	if !pa.Done || pa.Request.PlanNotes != "Make it sortable after all\nand bold" {
		t.Fatalf("notes lost on the last answer: %+v", pa.Request)
	}
	f.e.PlanReceived(ctx, f.q, id2, 960, p)
	if x, _ := f.q.RequestByID(ctx, id2); x.PlanNotes != "" {
		t.Fatalf("a new plan kept the old notes: %q", x.PlanNotes)
	}
}
