package lifecycle

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/thegamer1907/gopal-v2/bot/internal/store"
)

type fx struct {
	t   *testing.T
	s   *store.Store
	q   *store.Q
	e   Engine
	now time.Time
	dad int64
	son int64
}

func setup(t *testing.T) *fx {
	t.Helper()
	s, err := store.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	f := &fx{t: t, s: s, now: time.UnixMilli(1_700_000_000_000)}
	s.Now = func() time.Time { return f.now }
	f.e = Engine{Now: func() time.Time { return f.now }}
	f.q = s.Q()
	dad, _ := f.q.UpsertUser(context.Background(), 1, "client", "P")
	son, _ := f.q.UpsertUser(context.Background(), 2, "admin", "H")
	f.dad, f.son = dad.ID, son.ID
	return f
}

var ctx = context.Background()

func full(title string) Spec {
	return Spec{Title: title, DesiredBehavior: "do it", AcceptanceCriteria: []string{"it shows"}, ClientQuotes: []string{"karo"}}
}

// proposed creates a request for dad and reads it back.
func (f *fx) proposed(title string) (store.Request, Buttons) {
	f.t.Helper()
	if _, _, err := f.e.Draft(ctx, f.q, f.dad, "agent", full(title)); err != nil {
		f.t.Fatal(err)
	}
	req, b, err := f.e.Propose(ctx, f.q, f.dad, "agent", "Aap ye chahte hain…", "आप ये चाहते हैं…")
	if err != nil {
		f.t.Fatal(err)
	}
	return req, b
}

func TestDraftCreatesThenVersions(t *testing.T) {
	f := setup(t)
	req, created, err := f.e.Draft(ctx, f.q, f.dad, "agent", Spec{Title: "Bold total"})
	if err != nil || !created || req.State != "draft" || req.SpecVersion != 1 {
		t.Fatalf("%+v created=%v err=%v", req, created, err)
	}
	// Same spec again (a retried turn): no new version.
	req2, created, _ := f.e.Draft(ctx, f.q, f.dad, "agent", Spec{Title: " Bold total "})
	if created || req2.ID != req.ID || req2.SpecVersion != 1 {
		t.Fatalf("unchanged spec made a version: %+v", req2)
	}
	req3, _, _ := f.e.Draft(ctx, f.q, f.dad, "agent", full("Bold total row"))
	if req3.SpecVersion != 2 || req3.Title != "Bold total row" {
		t.Fatalf("%+v", req3)
	}
	// The admin's drafts are separate.
	other, created, _ := f.e.Draft(ctx, f.q, f.son, "agent", full("Admin thing"))
	if !created || other.ID == req.ID {
		t.Fatal("admin draft must be its own request")
	}
	if _, _, err := f.e.Draft(ctx, f.q, f.dad, "agent", Spec{}); err == nil {
		t.Fatal("empty title accepted")
	}
}

func TestProposeNeedsCompleteSpec(t *testing.T) {
	f := setup(t)
	if _, _, err := f.e.Propose(ctx, f.q, f.dad, "agent", "x", "y"); !isRejection(err) {
		t.Fatalf("propose without draft: %v", err)
	}
	f.e.Draft(ctx, f.q, f.dad, "agent", Spec{Title: "T"})
	_, _, err := f.e.Propose(ctx, f.q, f.dad, "agent", "x", "y")
	var r *Rejection
	if !errors.As(err, &r) || r.Reason != "spec is missing: desired_behavior, at least one acceptance criterion (update it with draft_spec first)" {
		t.Fatalf("got %v", err)
	}
	req, b := f.proposed("T")
	if req.State != "spec_pending_ok" || len(b) != 3 || len(b["spec_ok"]) != 22 {
		t.Fatalf("%+v %v", req, b)
	}
	sv, _ := f.q.SpecVersionOf(ctx, req.ID, req.SpecVersion)
	if sv.Readback != "Aap ye chahte hain…" || sv.ReadbackDevanagari != "आप ये चाहते हैं…" {
		t.Fatalf("readback not stored: %+v", sv)
	}
}

func TestSpecOkStartsBuildingOrQueues(t *testing.T) {
	f := setup(t)
	req, b := f.proposed("First")
	res, err := f.e.Tap(ctx, f.q, b["spec_ok"], f.dad, "client")
	if err != nil || res.Request.State != "building" || res.Start == nil || res.Start.ID != req.ID {
		t.Fatalf("%+v %v", res, err)
	}
	// Double tap: the same button is now used.
	if _, err := f.e.Tap(ctx, f.q, b["spec_ok"], f.dad, "client"); !errors.Is(err, ErrStaleButton) {
		t.Fatalf("double tap: %v", err)
	}
	// So is the sibling button of the same read-back.
	if _, err := f.e.Tap(ctx, f.q, b["cancel_ok"], f.dad, "client"); !errors.Is(err, ErrStaleButton) {
		t.Fatalf("sibling: %v", err)
	}
	// A second confirmed request waits in the queue; the admin may confirm too.
	_, b2 := f.proposed("Second")
	res2, err := f.e.Tap(ctx, f.q, b2["spec_ok"], f.son, "admin")
	if err != nil || res2.Request.State != "queued" || res2.Start != nil {
		t.Fatalf("%+v %v", res2, err)
	}
	// /done on the first starts the second (T5).
	_, next, err := f.e.Close(ctx, f.q, req.ID, "released", "admin")
	if err != nil || next == nil || next.ID != res2.Request.ID || next.State != "building" {
		t.Fatalf("next %+v err %v", next, err)
	}
}

func TestStaleButtons(t *testing.T) {
	f := setup(t)
	_, b := f.proposed("T")
	// Spec changed after the read-back: old buttons die, state goes back to draft (T3).
	req, _, _ := f.e.Draft(ctx, f.q, f.dad, "agent", full("T changed"))
	if req.State != "draft" {
		t.Fatalf("state %s", req.State)
	}
	if _, err := f.e.Tap(ctx, f.q, b["spec_ok"], f.dad, "client"); !errors.Is(err, ErrStaleButton) {
		t.Fatalf("outdated version: %v", err)
	}
	// Expired.
	_, b = f.proposed("T changed")
	f.now = f.now.Add(TokenTTL + time.Minute)
	if _, err := f.e.Tap(ctx, f.q, b["spec_ok"], f.dad, "client"); !errors.Is(err, ErrStaleButton) {
		t.Fatalf("expired: %v", err)
	}
	// Unknown token and a role that isn't allowed.
	if _, err := f.e.Tap(ctx, f.q, "forged", f.dad, "client"); !errors.Is(err, store.ErrNoConfirmation) {
		t.Fatalf("forged: %v", err)
	}
	if _, err := f.e.Tap(ctx, f.q, b["spec_ok"], 99, "stranger"); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("stranger: %v", err)
	}
}

func TestSpecChangeAndCancelFromReadback(t *testing.T) {
	f := setup(t)
	_, b := f.proposed("T")
	res, err := f.e.Tap(ctx, f.q, b["spec_change"], f.dad, "client")
	if err != nil || res.Request.State != "draft" {
		t.Fatalf("%+v %v", res, err)
	}
	_, b = f.proposed("T")
	res, err = f.e.Tap(ctx, f.q, b["cancel_ok"], f.dad, "client")
	if err != nil || res.Request.State != "cancelled" {
		t.Fatalf("%+v %v", res, err)
	}
	// A new request can start after a cancel.
	if _, created, _ := f.e.Draft(ctx, f.q, f.dad, "agent", full("New")); !created {
		t.Fatal("cancelled request still open")
	}
}

func TestAskCancelAndDecline(t *testing.T) {
	f := setup(t)
	req, rb := f.proposed("T")
	_, cb, err := f.e.AskCancel(ctx, f.q, req.ID)
	if err != nil || len(cb) != 2 {
		t.Fatalf("%v %v", cb, err)
	}
	// "Nahi": nothing changes, and the read-back buttons still work.
	if _, err := f.e.Tap(ctx, f.q, cb["cancel_no"], f.dad, "client"); err != nil {
		t.Fatal(err)
	}
	if res, err := f.e.Tap(ctx, f.q, rb["spec_ok"], f.dad, "client"); err != nil || res.Request.State != "building" {
		t.Fatalf("read-back after decline: %+v %v", res, err)
	}
	// Cancelling the request being built frees the slot for the queue.
	_, b2 := f.proposed("Queued one")
	q2, _ := f.e.Tap(ctx, f.q, b2["spec_ok"], f.dad, "client")
	_, cb, _ = f.e.AskCancel(ctx, f.q, req.ID)
	res, err := f.e.Tap(ctx, f.q, cb["cancel_ok"], f.dad, "client")
	if err != nil || res.Request.State != "cancelled" || res.Start == nil || res.Start.ID != q2.Request.ID {
		t.Fatalf("%+v %v", res, err)
	}
	if _, _, err := f.e.AskCancel(ctx, f.q, req.ID); !isRejection(err) {
		t.Fatal("cancel of a cancelled request accepted")
	}
}

func TestCloseGuards(t *testing.T) {
	f := setup(t)
	req, _ := f.proposed("T")
	if _, _, err := f.e.Close(ctx, f.q, req.ID, "released", "admin"); !isRejection(err) {
		t.Fatal("/done on a request that isn't being built")
	}
	if r, next, err := f.e.Close(ctx, f.q, req.ID, "cancelled", "admin"); err != nil || r.State != "cancelled" || next != nil {
		t.Fatalf("%+v %v %v", r, next, err)
	}
	if _, _, err := f.e.Close(ctx, f.q, 999, "cancelled", "admin"); !isRejection(err) {
		t.Fatal("missing request")
	}
}

func isRejection(err error) bool {
	var r *Rejection
	return errors.As(err, &r)
}
