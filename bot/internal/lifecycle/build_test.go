package lifecycle

import (
	"errors"
	"testing"
)

// building returns a request in the build slot (proposed, ✅, then a plan with
// nothing to decide).
func (f *fx) building(title string) int64 {
	f.t.Helper()
	_, b := f.proposed(title)
	res, err := f.e.Tap(ctx, f.q, b["spec_ok"], f.dad, "client")
	if err != nil || res.Request.State != "planning" {
		f.t.Fatalf("planning: %+v %v", res, err)
	}
	out, err := f.e.PlanReceived(ctx, f.q, res.Request.ID, 900, Plan{Summary: "just do it"})
	if err != nil || out.Request.State != "building" || !out.Build {
		f.t.Fatalf("building: %+v %v", out, err)
	}
	return res.Request.ID
}

func TestTrackPRAndDemo(t *testing.T) {
	f := setup(t)
	id := f.building("T")
	req, moved, err := f.e.TrackPR(ctx, f.q, id, 7, "u7", "aaa")
	if err != nil || moved || req.PRNumber != 7 || req.HeadSHA != "aaa" {
		t.Fatalf("%+v %v %v", req, moved, err)
	}
	// Same observation again: nothing changes.
	if _, moved, _ := f.e.TrackPR(ctx, f.q, id, 7, "u7", "aaa"); moved {
		t.Fatal("unchanged head reported as moved")
	}
	// Demo for a head that isn't current is refused.
	if _, _, err := f.e.DemoReady(ctx, f.q, id, "zzz", 1); !isRejection(err) {
		t.Fatalf("demo for old head: %v", err)
	}
	req, btns, err := f.e.DemoReady(ctx, f.q, id, "aaa", 1)
	if err != nil || req.State != "demo_sent" || len(btns) != 2 {
		t.Fatalf("%+v %v %v", req, btns, err)
	}
	// Once per head.
	if _, _, err := f.e.DemoReady(ctx, f.q, id, "aaa", 2); !isRejection(err) {
		t.Fatalf("second demo for the same head: %v", err)
	}
	// A push after the demo: back to building, the 🚀 shown is dead (T7/T12).
	req, moved, _ = f.e.TrackPR(ctx, f.q, id, 7, "u7", "bbb")
	if !moved || req.State != "building" {
		t.Fatalf("after push: %+v moved=%v", req, moved)
	}
	if _, err := f.e.Tap(ctx, f.q, btns["ship_ok"], f.dad, "client"); !errors.Is(err, ErrStaleButton) {
		t.Fatalf("ship after push: %v", err)
	}
	// The new head gets its own demo.
	if _, _, err := f.e.DemoReady(ctx, f.q, id, "bbb", 3); err != nil {
		t.Fatal(err)
	}
}

func TestShipTapAndMergeRelease(t *testing.T) {
	f := setup(t)
	id := f.building("First")
	_, b2 := f.proposed("Second")
	f.e.Tap(ctx, f.q, b2["spec_ok"], f.dad, "client") // queued
	f.e.TrackPR(ctx, f.q, id, 7, "u7", "aaa")
	_, btns, _ := f.e.DemoReady(ctx, f.q, id, "aaa", 1)

	res, err := f.e.Tap(ctx, f.q, btns["ship_ok"], f.dad, "client")
	if err != nil || res.Request.State != "shipping" || res.Request.ShipSHA != "aaa" {
		t.Fatalf("%+v %v", res, err)
	}
	// A failed guard goes back to demo_sent, stalled with the reason, keeping ship_sha.
	req, err := f.e.ShipFailed(ctx, f.q, id, false, "needs /approve")
	if err != nil || req.State != "demo_sent" || req.Stalled != "needs /approve" || req.ShipSHA != "aaa" {
		t.Fatalf("%+v %v", req, err)
	}
	// Retried and merged → releasing → released starts the queued request.
	f.q.SetRequestState(ctx, id, "shipping")
	req, err = f.e.Merged(ctx, f.q, id, "mmm", "v0.15.2", "bot")
	if err != nil || req.State != "releasing" || req.MergeSHA != "mmm" || req.Tag != "v0.15.2" || req.Stalled != "" {
		t.Fatalf("%+v %v", req, err)
	}
	req, next, err := f.e.Released(ctx, f.q, id, "https://rel")
	if err != nil || req.State != "released" || req.ReleaseURL != "https://rel" || next == nil || next.Title != "Second" || next.State != "planning" {
		t.Fatalf("%+v %+v %v", req, next, err)
	}
	if _, _, err := f.e.Released(ctx, f.q, id, "x"); !isRejection(err) {
		t.Fatal("released twice")
	}
}

func TestShipChangeAndRequestChanges(t *testing.T) {
	f := setup(t)
	id := f.building("T")
	if _, err := f.e.RequestChanges(ctx, f.q, id, "agent"); !isRejection(err) {
		t.Fatal("changes before a PR exists")
	}
	f.e.TrackPR(ctx, f.q, id, 7, "u7", "aaa")
	_, btns, _ := f.e.DemoReady(ctx, f.q, id, "aaa", 1)
	res, err := f.e.Tap(ctx, f.q, btns["ship_change"], f.dad, "client")
	if err != nil || res.Request.State != "demo_sent" {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := f.e.Tap(ctx, f.q, btns["ship_ok"], f.dad, "client"); !errors.Is(err, ErrStaleButton) {
		t.Fatal("🚀 still works after ✏️")
	}
	f.q.SetRequestBuild(ctx, id, map[string]any{"ci_fix_attempts": 2})
	req, err := f.e.RequestChanges(ctx, f.q, id, "agent")
	if err != nil || req.State != "building" || req.CIFixAttempts != 0 {
		t.Fatalf("%+v %v", req, err)
	}
}

func TestCIFailedStallsAfterTwoFixes(t *testing.T) {
	f := setup(t)
	id := f.building("T")
	f.e.TrackPR(ctx, f.q, id, 7, "u7", "aaa")
	for i := 1; i <= MaxCIFixes; i++ {
		req, fix, err := f.e.CIFailed(ctx, f.q, id, "aaa")
		if err != nil || !fix || req.CIFixAttempts != i {
			t.Fatalf("attempt %d: %+v %v %v", i, req, fix, err)
		}
	}
	req, fix, err := f.e.CIFailed(ctx, f.q, id, "aaa")
	if err != nil || fix || req.Stalled == "" {
		t.Fatalf("third failure: %+v fix=%v %v", req, fix, err)
	}
	if _, _, err := f.e.CIFailed(ctx, f.q, id, "aaa"); !isRejection(err) {
		t.Fatal("stalled request asked to fix again")
	}
	if _, _, err := f.e.CIFailed(ctx, f.q, id, "old"); !isRejection(err) {
		t.Fatal("failure of an old head counted")
	}
}

func TestApprove(t *testing.T) {
	f := setup(t)
	id := f.building("T")
	if _, err := f.e.Approve(ctx, f.q, id); !isRejection(err) {
		t.Fatal("approve without a PR")
	}
	f.e.TrackPR(ctx, f.q, id, 7, "u7", "aaa")
	req, err := f.e.Approve(ctx, f.q, id)
	if err != nil || req.AdminApprovedSHA != "aaa" {
		t.Fatalf("%+v %v", req, err)
	}
}
