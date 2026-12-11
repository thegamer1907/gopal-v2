package lifecycle

import (
	"context"
	"fmt"
	"slices"

	"github.com/thegamer1907/gopal-v2/bot/internal/store"
)

// M6 transitions (DESIGN §7.2, T6–T18): building → demo_sent → shipping → releasing →
// released, driven by what the reconciler reads from GitHub. Each re-checks the
// request's state and head commit, so a stale or duplicate observation changes nothing.

// MaxCIFixes is how many times Claude is asked to fix failing CI on one request before
// it's handed to Harshit (T8/T9).
const MaxCIFixes = 2

func (e Engine) active(ctx context.Context, q *store.Q, id int64) (store.Request, error) {
	req, err := q.RequestByID(ctx, id)
	if err != nil {
		return req, err
	}
	if !slices.Contains(store.ActiveStates, req.State) {
		return req, reject("request #%d is %s, not being built", id, req.State)
	}
	return req, nil
}

// TrackPR is T6/T7/T12: the request's PR and its current head. A new head invalidates the
// demo/ship buttons of the old one and sends a demoed request back to building.
// moved reports whether the head changed.
func (e Engine) TrackPR(ctx context.Context, q *store.Q, id, prNumber int64, prURL, head string) (req store.Request, moved bool, err error) {
	if req, err = e.active(ctx, q, id); err != nil {
		return req, false, err
	}
	if req.PRNumber == prNumber && req.HeadSHA == head {
		return req, false, nil
	}
	moved = req.HeadSHA != "" && req.HeadSHA != head
	if err := q.SetRequestBuild(ctx, id, map[string]any{"pr_number": prNumber, "pr_url": prURL, "head_sha": head}); err != nil {
		return req, false, err
	}
	if moved {
		if err := q.UseConfirmations(ctx, id, 0, "ship_ok", "ship_change"); err != nil {
			return req, false, err
		}
		if req.State == "demo_sent" {
			if err := q.SetRequestState(ctx, id, "building"); err != nil {
				return req, false, err
			}
		}
	}
	if err := q.AddRequestEvent(ctx, id, "github", "pr_head", req.State, "", fmt.Sprintf(`{"pr":%d,"head":%q}`, prNumber, head)); err != nil {
		return req, false, err
	}
	req, err = q.RequestByID(ctx, id)
	return req, moved, err
}

// DemoReady is T10: CI passed on the current head and the demo exists. Only once per
// head; returns the 🚀/✏️ buttons bound to it.
func (e Engine) DemoReady(ctx context.Context, q *store.Q, id int64, head string, runID int64) (store.Request, Buttons, error) {
	req, err := e.active(ctx, q, id)
	if err != nil {
		return req, nil, err
	}
	if req.State != "building" || req.HeadSHA != head {
		return req, nil, reject("request #%d is %s at %.7s, not building at %.7s", id, req.State, req.HeadSHA, head)
	}
	fresh, err := q.AddDemo(ctx, id, head, runID)
	if err != nil {
		return req, nil, err
	}
	if !fresh {
		return req, nil, reject("head %.7s was already demoed", head)
	}
	btns, err := e.tokens(ctx, q, id, head, "ship_ok", "ship_change")
	if err != nil {
		return req, nil, err
	}
	if err := q.SetRequestBuild(ctx, id, map[string]any{"stalled": "", "ci_fix_attempts": 0}); err != nil {
		return req, nil, err
	}
	if err := q.SetRequestState(ctx, id, "demo_sent"); err != nil {
		return req, nil, err
	}
	if err := q.AddRequestEvent(ctx, id, "github", "demo", "building", "demo_sent", fmt.Sprintf(`{"head":%q,"run":%d}`, head, runID)); err != nil {
		return req, nil, err
	}
	req, err = q.RequestByID(ctx, id)
	return req, btns, err
}

// CIFailed is T8/T9: CI failed on the current head. fix=true: ask Claude to fix it
// (attempts counted); fix=false: too many tries, the request is stalled for Harshit.
func (e Engine) CIFailed(ctx context.Context, q *store.Q, id int64, head string) (req store.Request, fix bool, err error) {
	if req, err = e.active(ctx, q, id); err != nil {
		return req, false, err
	}
	if req.HeadSHA != head || req.Stalled != "" {
		return req, false, reject("not the current head, or already stalled")
	}
	if req.CIFixAttempts < MaxCIFixes {
		err = q.SetRequestBuild(ctx, id, map[string]any{"ci_fix_attempts": req.CIFixAttempts + 1})
		fix = true
	} else {
		err = q.SetRequestBuild(ctx, id, map[string]any{"stalled": fmt.Sprintf("CI still failing after %d fixes", MaxCIFixes)})
	}
	if err != nil {
		return req, false, err
	}
	if err := q.AddRequestEvent(ctx, id, "github", "ci_failed", req.State, req.State, fmt.Sprintf(`{"head":%q,"fix":%v}`, head, fix)); err != nil {
		return req, false, err
	}
	req, err = q.RequestByID(ctx, id)
	return req, fix, err
}

// Stall marks a request as waiting on Harshit (reason shown in /requests); "" clears it.
func (e Engine) Stall(ctx context.Context, q *store.Q, id int64, reason string) error {
	if err := q.SetRequestBuild(ctx, id, map[string]any{"stalled": reason}); err != nil {
		return err
	}
	return q.AddRequestEvent(ctx, id, "bot", "stalled", "", "", fmt.Sprintf(`{"reason":%q}`, reason))
}

// RequestChanges is T11: the client (or Harshit) asks for changes on the PR. A demoed
// request goes back to building; its ship buttons stop working; CI-fix attempts reset.
func (e Engine) RequestChanges(ctx context.Context, q *store.Q, id int64, actor string) (store.Request, error) {
	req, err := e.active(ctx, q, id)
	if err != nil {
		return req, err
	}
	if req.PRNumber == 0 {
		return req, reject("request #%d has no pull request yet; the change can be noted for when it does", id)
	}
	if req.State != "building" && req.State != "demo_sent" {
		return req, reject("request #%d is %s; changes can't be made now", id, req.State)
	}
	if err := q.UseConfirmations(ctx, id, 0, "ship_ok", "ship_change"); err != nil {
		return req, err
	}
	if err := q.SetRequestBuild(ctx, id, map[string]any{"ci_fix_attempts": 0, "stalled": ""}); err != nil {
		return req, err
	}
	if req.State == "demo_sent" {
		if err := q.SetRequestState(ctx, id, "building"); err != nil {
			return req, err
		}
	}
	if err := q.AddRequestEvent(ctx, id, actor, "request_changes", req.State, "building", ""); err != nil {
		return req, err
	}
	return q.RequestByID(ctx, id)
}

// Approve is T15: Harshit approves the PR's current head (needed for PRs touching
// bot/ or .github/, which are never shipped on the client's tap alone, and for a PR
// changing migrations without an approved plan, whose demo is held until then).
func (e Engine) Approve(ctx context.Context, q *store.Q, id int64) (store.Request, error) {
	req, err := e.active(ctx, q, id)
	if err != nil {
		return req, err
	}
	if req.HeadSHA == "" {
		return req, reject("request #%d has no pull request yet", id)
	}
	fields := map[string]any{"admin_approved_sha": req.HeadSHA}
	if req.Stalled == SchemaHoldReason {
		fields["stalled"] = ""
	}
	if err := q.SetRequestBuild(ctx, id, fields); err != nil {
		return req, err
	}
	if err := q.AddRequestEvent(ctx, id, "admin", "approve", req.State, req.State, fmt.Sprintf(`{"head":%q}`, req.HeadSHA)); err != nil {
		return req, err
	}
	return q.RequestByID(ctx, id)
}

// ShipFailed is T16 and failed ship guards: back to demo_sent (guards; the client's tap
// is kept, so /approve or a green CI can retry) or building (merge conflict, head moved).
func (e Engine) ShipFailed(ctx context.Context, q *store.Q, id int64, toBuilding bool, reason string) (store.Request, error) {
	req, err := q.RequestByID(ctx, id)
	if err != nil {
		return req, err
	}
	if req.State != "shipping" {
		return req, reject("request #%d is %s, not shipping", id, req.State)
	}
	to := "demo_sent"
	fields := map[string]any{"stalled": reason}
	if toBuilding {
		to = "building"
		fields["ship_sha"] = ""
	}
	if err := q.SetRequestBuild(ctx, id, fields); err != nil {
		return req, err
	}
	if err := q.SetRequestState(ctx, id, to); err != nil {
		return req, err
	}
	if err := q.AddRequestEvent(ctx, id, "bot", "ship_failed", "shipping", to, fmt.Sprintf(`{"reason":%q}`, reason)); err != nil {
		return req, err
	}
	return q.RequestByID(ctx, id)
}

// Merged is T14's success (or a merge Harshit did by hand on GitHub, which the bot then
// releases the same way): record the merge and the tag being created → releasing.
func (e Engine) Merged(ctx context.Context, q *store.Q, id int64, mergeSHA, tag, actor string) (store.Request, error) {
	req, err := e.active(ctx, q, id)
	if err != nil {
		return req, err
	}
	if req.State == "releasing" {
		return req, nil
	}
	if err := q.UseConfirmations(ctx, id, 0); err != nil {
		return req, err
	}
	if err := q.SetRequestBuild(ctx, id, map[string]any{"merge_sha": mergeSHA, "tag": tag, "stalled": ""}); err != nil {
		return req, err
	}
	if err := q.SetRequestState(ctx, id, "releasing"); err != nil {
		return req, err
	}
	if err := q.AddRequestEvent(ctx, id, actor, "merged", req.State, "releasing", fmt.Sprintf(`{"merge":%q,"tag":%q}`, mergeSHA, tag)); err != nil {
		return req, err
	}
	return q.RequestByID(ctx, id)
}

// Released is T17: the release for the request's tag is published. The build slot
// frees and the next queued request starts (returned for its issue to be created).
func (e Engine) Released(ctx context.Context, q *store.Q, id int64, url string) (store.Request, *store.Request, error) {
	req, err := q.RequestByID(ctx, id)
	if err != nil {
		return req, nil, err
	}
	if req.State != "releasing" {
		return req, nil, reject("request #%d is %s, not releasing", id, req.State)
	}
	if err := q.SetRequestBuild(ctx, id, map[string]any{"release_url": url, "stalled": ""}); err != nil {
		return req, nil, err
	}
	if err := q.SetRequestState(ctx, id, "released"); err != nil {
		return req, nil, err
	}
	if err := q.AddRequestEvent(ctx, id, "github", "released", "releasing", "released", fmt.Sprintf(`{"url":%q}`, url)); err != nil {
		return req, nil, err
	}
	next, err := e.startNext(ctx, q, "bot")
	if err != nil {
		return req, nil, err
	}
	req, err = q.RequestByID(ctx, id)
	return req, next, err
}

// ResumeShip retries a ship that was held back (e.g. waiting for /approve): the client
// already tapped 🚀 on the current head.
func (e Engine) ResumeShip(ctx context.Context, q *store.Q, id int64) (store.Request, bool, error) {
	req, err := e.active(ctx, q, id)
	if err != nil {
		return req, false, err
	}
	if req.State != "demo_sent" || req.ShipSHA == "" || req.ShipSHA != req.HeadSHA {
		return req, false, nil
	}
	if err := q.SetRequestState(ctx, id, "shipping"); err != nil {
		return req, false, err
	}
	if err := q.AddRequestEvent(ctx, id, "admin", "resume_ship", "demo_sent", "shipping", ""); err != nil {
		return req, false, err
	}
	req, err = q.RequestByID(ctx, id)
	return req, true, err
}
