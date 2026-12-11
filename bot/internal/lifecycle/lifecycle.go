// Package lifecycle is the request state machine (bot/docs/DESIGN.md §7). Every
// transition is a function that checks its guards in code, changes the state and
// writes an audit event, all on the caller's transaction (*store.Q). Side effects
// (messages, GitHub calls) are the caller's job, decided from the returned values.
//
// M5 covers T1–T5 and T19: draft → spec_pending_ok → (queued →) building, and cancel.
// Until M6, a building request is finished by the admin's /done.
package lifecycle

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/thegamer1907/gopal-v2/bot/internal/store"
)

// MaxChanges is how many changes one request may bundle. Each request is one Claude
// run, one PR, one demo and one 🚀, so a bundle saves runs, but a bigger one makes a
// longer run and a longer demo for the client to check.
const MaxChanges = 5

// Change is one change in a request: an English spec with the client's own words.
type Change struct {
	Title              string   `json:"title"`
	Problem            string   `json:"problem"`
	DesiredBehavior    string   `json:"desired_behavior"`
	AcceptanceCriteria []string `json:"acceptance_criteria"`
	OutOfScope         []string `json:"out_of_scope"`
	ClientQuotes       []string `json:"client_quotes"`
	PhotoNotes         string   `json:"photo_notes"` // photos described in words; never uploaded (public repo)
}

// Spec is what gets built: the changes collected in one request, numbered from 1 in
// order. They're read back together after each one is clear, and built together after ✅.
type Spec struct {
	Changes []Change `json:"changes"`
}

func (c Change) normalized() Change {
	clean := func(xs []string) []string {
		var out []string
		for _, x := range xs {
			if x = strings.TrimSpace(x); x != "" {
				out = append(out, x)
			}
		}
		return out
	}
	c.Title = strings.TrimSpace(c.Title)
	c.Problem = strings.TrimSpace(c.Problem)
	c.DesiredBehavior = strings.TrimSpace(c.DesiredBehavior)
	c.PhotoNotes = strings.TrimSpace(c.PhotoNotes)
	c.AcceptanceCriteria, c.OutOfScope, c.ClientQuotes = clean(c.AcceptanceCriteria), clean(c.OutOfScope), clean(c.ClientQuotes)
	return c
}

// Title names the request (and its GitHub issue): the first change's title, plus how
// many more there are.
func (s Spec) Title() string {
	switch len(s.Changes) {
	case 0:
		return ""
	case 1:
		return s.Changes[0].Title
	default:
		return fmt.Sprintf("%s (+%d more)", s.Changes[0].Title, len(s.Changes)-1)
	}
}

// Missing lists what a spec needs before it can be read back for confirmation (T2).
// With several changes, each gap names its change ("change 2: desired_behavior").
func (s Spec) Missing() []string {
	if len(s.Changes) == 0 {
		return []string{"at least one change"}
	}
	var m []string
	for i, c := range s.Changes {
		prefix := ""
		if len(s.Changes) > 1 {
			prefix = fmt.Sprintf("change %d: ", i+1)
		}
		if c.Title == "" {
			m = append(m, prefix+"title")
		}
		if c.DesiredBehavior == "" {
			m = append(m, prefix+"desired_behavior")
		}
		if len(c.AcceptanceCriteria) == 0 {
			m = append(m, prefix+"at least one acceptance criterion")
		}
	}
	return m
}

// ParseSpec reads a stored spec. Specs saved before bundling (2026-12-01) were a
// single change at the top level; they read as a one-change spec.
func ParseSpec(js string) (Spec, error) {
	var raw struct {
		Changes []Change `json:"changes"`
		Change
	}
	if err := json.Unmarshal([]byte(js), &raw); err != nil {
		return Spec{}, err
	}
	if len(raw.Changes) == 0 && (raw.Title != "" || raw.DesiredBehavior != "") {
		raw.Changes = []Change{raw.Change}
	}
	return Spec{Changes: raw.Changes}, nil
}

// Rejection is a guard that refused a transition; Reason is safe to show the model
// (agent tools) or to log. Taps use the more specific errors below.
type Rejection struct{ Reason string }

func (r *Rejection) Error() string { return r.Reason }

func reject(format string, a ...any) error { return &Rejection{Reason: fmt.Sprintf(format, a...)} }

// Tap errors (the user tapped a button that no longer applies).
var (
	ErrStaleButton = errors.New("button no longer valid")
	ErrNotAllowed  = errors.New("tapper not allowed")
)

// TokenTTL is how long read-back buttons stay valid.
const TokenTTL = 7 * 24 * time.Hour

type Engine struct {
	Now func() time.Time
}

func (e Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

// Draft is T1 (and T3 via a new version): add a change to the user's open request
// (number 0; a new request if there's none) or replace change number n (from 1).
// An unchanged spec doesn't make a new version (so a retried agent turn is harmless).
// A request awaiting the ✅ tap goes back to draft, and its buttons stop working.
func (e Engine) Draft(ctx context.Context, q *store.Q, userID int64, actor string, number int, c Change) (req store.Request, created bool, err error) {
	c = c.normalized()
	if c.Title == "" {
		return req, false, reject("title is required")
	}
	req, ok, err := q.OpenRequestOf(ctx, userID)
	if err != nil {
		return req, false, err
	}
	if !ok {
		if number != 0 {
			return req, false, reject("there is no open request: add the change with change_number 0")
		}
		js, _ := json.Marshal(Spec{Changes: []Change{c}})
		id, err := q.InsertRequest(ctx, userID, c.Title)
		if err != nil {
			return req, false, err
		}
		if err := q.AddSpecVersion(ctx, store.SpecVersion{RequestID: id, Version: 1, Spec: string(js)}); err != nil {
			return req, false, err
		}
		if err := q.SetRequestSpec(ctx, id, 1, c.Title); err != nil {
			return req, false, err
		}
		if err := q.AddRequestEvent(ctx, id, actor, "draft", "", "draft", `{"version":1,"change":1}`); err != nil {
			return req, false, err
		}
		req, err = q.RequestByID(ctx, id)
		return req, true, err
	}
	s, err := e.currentSpec(ctx, q, req)
	if err != nil {
		return req, false, err
	}
	if number == 0 {
		for i, old := range s.Changes {
			if reflect.DeepEqual(old, c) {
				return req, false, nil // a retried turn re-adding the same change
			}
			if strings.EqualFold(old.Title, c.Title) {
				return req, false, reject("change %d already has this title: to update it, use change_number %d", i+1, i+1)
			}
		}
	}
	switch {
	case number == 0 && len(s.Changes) >= MaxChanges:
		return req, false, reject("request #%d already has %d changes, the most one request can hold: propose it so it gets built; further wishes become the next request after the ✅", req.ID, MaxChanges)
	case number == 0:
		s.Changes = append(s.Changes, c)
		number = len(s.Changes)
	case number < 0 || number > len(s.Changes):
		return req, false, reject("request #%d has changes 1 to %d; use change_number 0 to add a new one", req.ID, len(s.Changes))
	default:
		s.Changes[number-1] = c
	}
	req, err = e.saveSpec(ctx, q, req, actor, "draft", s, number)
	return req, false, err
}

// RemoveChange drops change number n from the user's open request (agent remove_change).
// The last change can't be removed: dropping the whole request is cancel_request.
func (e Engine) RemoveChange(ctx context.Context, q *store.Q, userID int64, actor string, number int) (store.Request, error) {
	req, ok, err := q.OpenRequestOf(ctx, userID)
	if err != nil {
		return req, err
	}
	if !ok {
		return req, reject("there is no open request")
	}
	s, err := e.currentSpec(ctx, q, req)
	if err != nil {
		return req, err
	}
	if number < 1 || number > len(s.Changes) {
		return req, reject("request #%d has changes 1 to %d", req.ID, len(s.Changes))
	}
	if len(s.Changes) == 1 {
		return req, reject("that's the only change in request #%d: use cancel_request to drop the request", req.ID)
	}
	s.Changes = slices.Delete(s.Changes, number-1, number)
	return e.saveSpec(ctx, q, req, actor, "remove_change", s, number)
}

func (e Engine) currentSpec(ctx context.Context, q *store.Q, req store.Request) (Spec, error) {
	sv, err := q.SpecVersionOf(ctx, req.ID, req.SpecVersion)
	if err != nil {
		return Spec{}, err
	}
	return ParseSpec(sv.Spec)
}

// saveSpec stores s as the request's next version, unless it's unchanged.
func (e Engine) saveSpec(ctx context.Context, q *store.Q, req store.Request, actor, event string, s Spec, number int) (store.Request, error) {
	js, _ := json.Marshal(s)
	cur, err := q.SpecVersionOf(ctx, req.ID, req.SpecVersion)
	if err != nil {
		return req, err
	}
	if cur.Spec == string(js) {
		return req, nil
	}
	v := req.SpecVersion + 1
	if err := q.AddSpecVersion(ctx, store.SpecVersion{RequestID: req.ID, Version: v, Spec: string(js)}); err != nil {
		return req, err
	}
	if err := q.SetRequestSpec(ctx, req.ID, v, s.Title()); err != nil {
		return req, err
	}
	if req.State == "spec_pending_ok" {
		if err := q.UseConfirmations(ctx, req.ID, 0); err != nil {
			return req, err
		}
		if err := q.SetRequestState(ctx, req.ID, "draft"); err != nil {
			return req, err
		}
	}
	if err := q.AddRequestEvent(ctx, req.ID, actor, event, req.State, "draft", fmt.Sprintf(`{"version":%d,"change":%d}`, v, number)); err != nil {
		return req, err
	}
	return q.RequestByID(ctx, req.ID)
}

// Buttons is the set of tokens for one read-back (spec_ok, spec_more, spec_change,
// cancel_ok).
type Buttons map[string]string // kind → token

// Propose is T2: read the current spec back for confirmation. Allowed from draft, and
// again from spec_pending_ok (re-sends fresh buttons; the old ones stop working).
func (e Engine) Propose(ctx context.Context, q *store.Q, userID int64, actor, readback, devanagari string) (store.Request, Buttons, error) {
	req, ok, err := q.OpenRequestOf(ctx, userID)
	if err != nil {
		return req, nil, err
	}
	if !ok {
		return req, nil, reject("no open request: call draft_spec first")
	}
	s, err := e.currentSpec(ctx, q, req)
	if err != nil {
		return req, nil, err
	}
	if miss := s.Missing(); len(miss) > 0 {
		return req, nil, reject("spec is missing: %s (update it with draft_spec first)", strings.Join(miss, ", "))
	}
	if strings.TrimSpace(readback) == "" {
		return req, nil, reject("readback is required")
	}
	if err := q.SetReadback(ctx, req.ID, req.SpecVersion, strings.TrimSpace(readback), strings.TrimSpace(devanagari)); err != nil {
		return req, nil, err
	}
	if err := q.UseConfirmations(ctx, req.ID, 0); err != nil {
		return req, nil, err
	}
	// ➕ (add another change) only while the request has room for one.
	kinds := []string{"spec_ok", "spec_change", "cancel_ok"}
	if len(s.Changes) < MaxChanges {
		kinds = append(kinds, "spec_more")
	}
	btns, err := e.tokens(ctx, q, req.ID, strconv.Itoa(req.SpecVersion), kinds...)
	if err != nil {
		return req, nil, err
	}
	if req.State != "spec_pending_ok" {
		if err := q.SetRequestState(ctx, req.ID, "spec_pending_ok"); err != nil {
			return req, nil, err
		}
	}
	if err := q.AddRequestEvent(ctx, req.ID, actor, "propose", req.State, "spec_pending_ok", fmt.Sprintf(`{"version":%d}`, req.SpecVersion)); err != nil {
		return req, nil, err
	}
	req, err = q.RequestByID(ctx, req.ID)
	return req, btns, err
}

// AskCancel prepares the confirm buttons for cancelling a request (agent cancel_request).
// Allowed for any request that isn't finished; the cancel happens only on the tap.
func (e Engine) AskCancel(ctx context.Context, q *store.Q, requestID int64) (store.Request, Buttons, error) {
	req, err := q.RequestByID(ctx, requestID)
	if err != nil {
		return req, nil, reject("no request #%d", requestID)
	}
	if req.State == "released" || req.State == "cancelled" {
		return req, nil, reject("request #%d is already %s", requestID, req.State)
	}
	btns, err := e.tokens(ctx, q, req.ID, "state:"+req.State, "cancel_ok", "cancel_no")
	return req, btns, err
}

func (e Engine) tokens(ctx context.Context, q *store.Q, requestID int64, boundTo string, kinds ...string) (Buttons, error) {
	b := Buttons{}
	for _, k := range kinds {
		tok := newToken()
		if err := q.AddConfirmation(ctx, store.Confirmation{Token: tok, RequestID: requestID, Kind: k, BoundTo: boundTo,
			ExpiresAt: e.now().Add(TokenTTL)}); err != nil {
			return nil, err
		}
		b[k] = tok
	}
	return b, nil
}

// newToken is 16 random bytes, base64url: 22 chars, well inside callback_data's 64 bytes.
func newToken() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err) // crypto/rand never fails on supported platforms
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}

// TapResult says what a tap did.
type TapResult struct {
	Kind    string        // spec_ok | spec_more | spec_change | cancel_ok | cancel_no | ship_ok | ship_change | plan_answer
	Request store.Request // after the transition
	From    string        // state before
	// Start is set when a request got the build slot (planning: T4 directly, or T5 after
	// a cancel freed it): the caller creates its GitHub issue.
	Start *store.Request
	// Plan is set for plan_answer: what Harshit's answer did.
	Plan *PlanAnswer
}

// Tap handles a button press (T3, T4, T19). role is the tapper's role ("client" or
// "admin"); both may confirm. A tap on a used, expired or outdated button returns
// ErrStaleButton and changes nothing.
func (e Engine) Tap(ctx context.Context, q *store.Q, token string, tapperUserID int64, role string) (TapResult, error) {
	if role != "client" && role != "admin" {
		return TapResult{}, ErrNotAllowed
	}
	c, err := q.ConfirmationByToken(ctx, token)
	if err != nil {
		return TapResult{}, err
	}
	req, err := q.RequestByID(ctx, c.RequestID)
	if err != nil {
		return TapResult{}, err
	}
	res := TapResult{Kind: c.Kind, Request: req, From: req.State}
	if c.Used || e.now().After(c.ExpiresAt) {
		return res, ErrStaleButton
	}
	actor := fmt.Sprintf("%s:%d", role, tapperUserID)
	switch c.Kind {
	case "spec_ok", "spec_more", "spec_change":
		if req.State != "spec_pending_ok" || c.BoundTo != strconv.Itoa(req.SpecVersion) {
			return res, ErrStaleButton
		}
	case "cancel_ok", "cancel_no":
		if c.BoundTo != strconv.Itoa(req.SpecVersion) && c.BoundTo != "state:"+req.State {
			return res, ErrStaleButton
		}
	case "ship_ok", "ship_change":
		// Bound to the exact head shown in the demo: anything pushed since makes it stale.
		if req.State != "demo_sent" || c.BoundTo != req.HeadSHA {
			return res, ErrStaleButton
		}
	case "plan_answer": // its own path: answering one item leaves the others' buttons working
		return e.planTap(ctx, q, c, res, role, actor)
	default:
		return res, ErrStaleButton
	}
	if c.Kind == "cancel_no" {
		// Only the cancel prompt goes away; an open read-back keeps its buttons.
		if err := q.UseConfirmations(ctx, req.ID, tapperUserID, "cancel_ok", "cancel_no"); err != nil {
			return res, err
		}
		return res, q.AddRequestEvent(ctx, req.ID, actor, "cancel_declined", req.State, req.State, "")
	}
	if err := q.UseConfirmations(ctx, req.ID, tapperUserID); err != nil {
		return res, err
	}

	to := req.State
	switch c.Kind {
	case "spec_ok": // T4: Claude plans first
		active, busy, err := q.ActiveRequest(ctx)
		if err != nil {
			return res, err
		}
		to = "planning"
		if busy && active.ID != req.ID {
			to = "queued"
		}
	case "spec_change", "spec_more": // T3; ➕ means another change is coming
		to = "draft"
	case "cancel_ok": // T19
		to = "cancelled"
	case "ship_ok": // T13: the ship job runs the guards and merges this exact head
		to = "shipping"
		if err := q.SetRequestBuild(ctx, req.ID, map[string]any{"ship_sha": req.HeadSHA, "stalled": ""}); err != nil {
			return res, err
		}
	case "ship_change": // the client will say what to change; the agent sends it to Claude
		to = "demo_sent"
	}
	if err := q.SetRequestState(ctx, req.ID, to); err != nil {
		return res, err
	}
	if err := q.AddRequestEvent(ctx, req.ID, actor, c.Kind, req.State, to, fmt.Sprintf(`{"version":%d}`, req.SpecVersion)); err != nil {
		return res, err
	}
	if res.Request, err = q.RequestByID(ctx, req.ID); err != nil {
		return res, err
	}
	if to == "planning" {
		r := res.Request
		res.Start = &r
	}
	if to == "cancelled" && slices.Contains(store.ActiveStates, req.State) {
		res.Start, err = e.startNext(ctx, q, actor)
	}
	return res, err
}

// Close ends a request from an admin command: /cancel (cancelled) or /done (released,
// standing in for M6's ship flow). If it held the build slot, the next queued request
// starts (T5) and is returned for the caller to create its issue.
func (e Engine) Close(ctx context.Context, q *store.Q, requestID int64, to, actor string) (store.Request, *store.Request, error) {
	req, err := q.RequestByID(ctx, requestID)
	if err != nil {
		return req, nil, reject("no request #%d", requestID)
	}
	switch {
	case req.State == "released" || req.State == "cancelled":
		return req, nil, reject("request #%d is already %s", requestID, req.State)
	case to == "released" && !slices.Contains(store.ActiveStates, req.State):
		return req, nil, reject("request #%d is %s, not being built; use /cancel", requestID, req.State)
	case to != "released" && to != "cancelled":
		return req, nil, reject("bad target state %q", to)
	}
	if err := q.UseConfirmations(ctx, req.ID, 0); err != nil {
		return req, nil, err
	}
	if err := q.SetRequestState(ctx, req.ID, to); err != nil {
		return req, nil, err
	}
	if err := q.AddRequestEvent(ctx, req.ID, actor, "close", req.State, to, ""); err != nil {
		return req, nil, err
	}
	var next *store.Request
	if slices.Contains(store.ActiveStates, req.State) {
		if next, err = e.startNext(ctx, q, actor); err != nil {
			return req, nil, err
		}
	}
	req, err = q.RequestByID(ctx, req.ID)
	return req, next, err
}

// startNext is T5: the oldest queued request gets the build slot (planning first).
func (e Engine) startNext(ctx context.Context, q *store.Q, actor string) (*store.Request, error) {
	queued, err := q.QueuedRequests(ctx)
	if err != nil || len(queued) == 0 {
		return nil, err
	}
	next := queued[0]
	if err := q.SetRequestState(ctx, next.ID, "planning"); err != nil {
		return nil, err
	}
	if err := q.AddRequestEvent(ctx, next.ID, actor, "start_from_queue", "queued", "planning", ""); err != nil {
		return nil, err
	}
	r, err := q.RequestByID(ctx, next.ID)
	return &r, err
}
