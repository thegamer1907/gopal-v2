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
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/thegamer1907/gopal-v2/bot/internal/store"
)

// Spec is what gets built: an English spec with the client's own words.
type Spec struct {
	Title              string   `json:"title"`
	Problem            string   `json:"problem"`
	DesiredBehavior    string   `json:"desired_behavior"`
	AcceptanceCriteria []string `json:"acceptance_criteria"`
	OutOfScope         []string `json:"out_of_scope"`
	ClientQuotes       []string `json:"client_quotes"`
	PhotoNotes         string   `json:"photo_notes"` // photos described in words; never uploaded (public repo)
}

func (s Spec) normalized() Spec {
	clean := func(xs []string) []string {
		var out []string
		for _, x := range xs {
			if x = strings.TrimSpace(x); x != "" {
				out = append(out, x)
			}
		}
		return out
	}
	s.Title = strings.TrimSpace(s.Title)
	s.Problem = strings.TrimSpace(s.Problem)
	s.DesiredBehavior = strings.TrimSpace(s.DesiredBehavior)
	s.PhotoNotes = strings.TrimSpace(s.PhotoNotes)
	s.AcceptanceCriteria, s.OutOfScope, s.ClientQuotes = clean(s.AcceptanceCriteria), clean(s.OutOfScope), clean(s.ClientQuotes)
	return s
}

// Missing lists what a spec needs before it can be read back for confirmation (T2).
func (s Spec) Missing() []string {
	var m []string
	if s.Title == "" {
		m = append(m, "title")
	}
	if s.DesiredBehavior == "" {
		m = append(m, "desired_behavior")
	}
	if len(s.AcceptanceCriteria) == 0 {
		m = append(m, "at least one acceptance criterion")
	}
	return m
}

func ParseSpec(js string) (Spec, error) {
	var s Spec
	err := json.Unmarshal([]byte(js), &s)
	return s, err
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

// Draft is T1 (and T3 via a new version): create or update the user's open request.
// An unchanged spec doesn't make a new version (so a retried agent turn is harmless).
// A request awaiting the ✅ tap goes back to draft, and its buttons stop working.
func (e Engine) Draft(ctx context.Context, q *store.Q, userID int64, actor string, s Spec) (req store.Request, created bool, err error) {
	s = s.normalized()
	if s.Title == "" {
		return req, false, reject("title is required")
	}
	js, _ := json.Marshal(s)
	req, ok, err := q.OpenRequestOf(ctx, userID)
	if err != nil {
		return req, false, err
	}
	if !ok {
		id, err := q.InsertRequest(ctx, userID, s.Title)
		if err != nil {
			return req, false, err
		}
		if err := q.AddSpecVersion(ctx, store.SpecVersion{RequestID: id, Version: 1, Spec: string(js)}); err != nil {
			return req, false, err
		}
		if err := q.SetRequestSpec(ctx, id, 1, s.Title); err != nil {
			return req, false, err
		}
		if err := q.AddRequestEvent(ctx, id, actor, "draft", "", "draft", `{"version":1}`); err != nil {
			return req, false, err
		}
		req, err = q.RequestByID(ctx, id)
		return req, true, err
	}
	cur, err := q.SpecVersionOf(ctx, req.ID, req.SpecVersion)
	if err != nil {
		return req, false, err
	}
	if cur.Spec == string(js) {
		return req, false, nil
	}
	v := req.SpecVersion + 1
	if err := q.AddSpecVersion(ctx, store.SpecVersion{RequestID: req.ID, Version: v, Spec: string(js)}); err != nil {
		return req, false, err
	}
	if err := q.SetRequestSpec(ctx, req.ID, v, s.Title); err != nil {
		return req, false, err
	}
	if req.State == "spec_pending_ok" {
		if err := q.UseConfirmations(ctx, req.ID, 0); err != nil {
			return req, false, err
		}
		if err := q.SetRequestState(ctx, req.ID, "draft"); err != nil {
			return req, false, err
		}
	}
	if err := q.AddRequestEvent(ctx, req.ID, actor, "draft", req.State, "draft", fmt.Sprintf(`{"version":%d}`, v)); err != nil {
		return req, false, err
	}
	req, err = q.RequestByID(ctx, req.ID)
	return req, false, err
}

// Buttons is the set of tokens for one read-back (spec_ok, spec_change, cancel_ok).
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
	sv, err := q.SpecVersionOf(ctx, req.ID, req.SpecVersion)
	if err != nil {
		return req, nil, err
	}
	s, err := ParseSpec(sv.Spec)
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
	btns, err := e.tokens(ctx, q, req.ID, strconv.Itoa(req.SpecVersion), "spec_ok", "spec_change", "cancel_ok")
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
	Kind    string        // spec_ok | spec_change | cancel_ok | cancel_no
	Request store.Request // after the transition
	From    string        // state before
	// Start is set when a request entered building (T4 directly, or T5 after a cancel
	// freed the slot): the caller creates its GitHub issue.
	Start *store.Request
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
	case "spec_ok", "spec_change":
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
	case "spec_ok": // T4
		active, busy, err := q.ActiveRequest(ctx)
		if err != nil {
			return res, err
		}
		to = "building"
		if busy && active.ID != req.ID {
			to = "queued"
		}
	case "spec_change": // T3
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
	if to == "building" {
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

// startNext is T5: the oldest queued request enters building.
func (e Engine) startNext(ctx context.Context, q *store.Q, actor string) (*store.Request, error) {
	queued, err := q.QueuedRequests(ctx)
	if err != nil || len(queued) == 0 {
		return nil, err
	}
	next := queued[0]
	if err := q.SetRequestState(ctx, next.ID, "building"); err != nil {
		return nil, err
	}
	if err := q.AddRequestEvent(ctx, next.ID, actor, "start_from_queue", "queued", "building", ""); err != nil {
		return nil, err
	}
	r, err := q.RequestByID(ctx, next.ID)
	return &r, err
}
