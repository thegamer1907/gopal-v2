package runner

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/thegamer1907/gopal-v2/bot/internal/github"
	"github.com/thegamer1907/gopal-v2/bot/internal/lifecycle"
	"github.com/thegamer1907/gopal-v2/bot/internal/store"
)

// The reconciler moves the request in the build slot forward by reading GitHub
// (DESIGN §7.2 T6–T18). It runs every ReconcileEvery and whenever a webhook nudges it.
// Webhooks are never trusted as data: a nudge only means "look now", and the truth is
// always re-read with the App's token. Network calls happen outside transactions; each
// decision is a lifecycle transition plus outbox effects in one transaction.

// CIWorkflow is the workflow file whose runs gate the demo and the ship.
const CIWorkflow = "ci.yml"

// NoPRAfter: Harshit is told if Claude hasn't opened a PR this long after the issue
// (T21). It's usually a question on the issue.
const NoPRAfter = 2 * time.Hour

// Nudge asks for a reconcile soon (webhook received); never blocks.
func (r *Runner) Nudge() { poke(r.nudge) }

func (r *Runner) reconcileLoop(ctx context.Context) {
	t := time.NewTicker(r.ReconcileEvery)
	defer t.Stop()
	for {
		if r.GitHub != nil {
			if err := r.Reconcile(ctx); err != nil && ctx.Err() == nil {
				r.Log.Warn("reconcile failed", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-r.nudge:
			// Let a burst of webhooks settle (a push fires several).
			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
			drain(r.nudge)
		}
	}
}

func drain(ch chan struct{}) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

// Reconcile looks at the request in the build slot once.
func (r *Runner) Reconcile(ctx context.Context) error {
	r.defaults()
	req, ok, err := r.Store.Q().ActiveRequest(ctx)
	if err != nil || !ok || r.GitHub == nil || req.IssueNumber == 0 {
		return err
	}
	switch req.State {
	case "awaiting_harshit":
		return nil // Harshit's answers move it on (planAnswered)
	case "planning":
		if handled, err := r.checkPlan(ctx, req); err != nil || handled {
			return err
		}
		if r.Store.Now().Sub(req.UpdatedAt) > NoPlanAfter {
			return r.stallOnce(ctx, req, "no plan from Claude yet",
				fmt.Sprintf("⏳ No plan yet from Claude for request #%d %q, %s after the issue. Check the Claude Code run: %s",
					req.ID, req.Title, NoPlanAfter, req.IssueURL))
		}
		return nil
	case "building":
		// Claude may stop mid-build with a new plan (a question it hit while building).
		if handled, err := r.checkPlan(ctx, req); err != nil || handled {
			return err
		}
	}
	if req.PRNumber == 0 {
		return r.findPR(ctx, req)
	}
	pr, err := r.GitHub.GetPR(ctx, req.PRNumber)
	if err != nil {
		return fmt.Errorf("get PR #%d: %w", req.PRNumber, err)
	}
	if pr.Merged() {
		return r.onMerged(ctx, req, pr)
	}
	if pr.State == "closed" {
		return r.stallOnce(ctx, req, fmt.Sprintf("PR #%d was closed without merging", pr.Number),
			fmt.Sprintf("⚠️ PR #%d for request #%d %q was closed without merging. /cancel %d to drop the request, or reopen the PR.", pr.Number, req.ID, req.Title, req.ID))
	}
	if pr.Head.SHA != req.HeadSHA {
		if err := r.Store.Tx(ctx, func(q *store.Q) error {
			var err error
			req, _, err = r.Lifecycle.TrackPR(ctx, q, req.ID, pr.Number, pr.URL, pr.Head.SHA)
			return err
		}); err != nil {
			return err
		}
	}
	switch req.State {
	case "building":
		return r.checkCI(ctx, req)
	case "shipping":
		return r.enqueueOnce(ctx, fmt.Sprintf("req:%d:ship:%s", req.ID, req.ShipSHA), "gh.ship", ShipJob{RequestID: req.ID, SHA: req.ShipSHA})
	case "releasing":
		return r.checkRelease(ctx, req)
	}
	return nil
}

// linksIssue: "Closes #12" (or fixes/resolves) in a PR body.
func linksIssue(body string, issue int64) bool {
	re := regexp.MustCompile(fmt.Sprintf(`(?i)\b(close[sd]?|fix(e[sd])?|resolve[sd]?)\s*:?\s+#%d\b`, issue))
	return re.MatchString(body)
}

func (r *Runner) findPR(ctx context.Context, req store.Request) error {
	prs, err := r.GitHub.ListPRs(ctx)
	if err != nil {
		return fmt.Errorf("list PRs: %w", err)
	}
	var found *github.PR
	for i, p := range prs {
		if !linksIssue(p.Body, req.IssueNumber) {
			continue
		}
		if found == nil || (p.State == "open" && found.State != "open") {
			found = &prs[i]
		}
	}
	if found == nil {
		if r.Store.Now().Sub(req.UpdatedAt) > NoPRAfter {
			return r.stallOnce(ctx, req, "no PR from Claude yet",
				fmt.Sprintf("⏳ No PR yet for request #%d %q, %s after the issue. Claude may have asked a question: %s",
					req.ID, req.Title, NoPRAfter, req.IssueURL))
		}
		return nil
	}
	return r.Store.Tx(ctx, func(q *store.Q) error {
		got, _, err := r.Lifecycle.TrackPR(ctx, q, req.ID, found.Number, found.URL, found.Head.SHA)
		if err != nil {
			return err
		}
		r.Log.Info("PR found", "request", req.ID, "pr", found.Number)
		if req.Stalled != "" {
			if err := r.Lifecycle.Stall(ctx, q, req.ID, ""); err != nil {
				return err
			}
		}
		return r.notifyAdmin(ctx, q, fmt.Sprintf("req:%d:pr:%d", req.ID, found.Number),
			fmt.Sprintf("🔧 Claude opened PR #%d for request #%d %q: %s", found.Number, got.ID, got.Title, found.URL))
	})
}

// checkCI looks at ci.yml's newest run for the PR head: demo when green, Claude fixes
// when red (twice), Harshit after that.
func (r *Runner) checkCI(ctx context.Context, req store.Request) error {
	if req.Stalled != "" && req.Stalled != lifecycle.SchemaHoldReason {
		return nil // waiting on Harshit (a schema hold is re-checked: /approve or a new head lifts it)
	}
	runs, err := r.GitHub.RunsForSHA(ctx, CIWorkflow, req.HeadSHA)
	if err != nil {
		return fmt.Errorf("CI runs: %w", err)
	}
	var run *github.Run
	for i, x := range runs {
		if x.Event == "pull_request" || x.Event == "workflow_dispatch" {
			run = &runs[i]
			break
		}
	}
	if run == nil || run.Status != "completed" {
		return nil // not started or still running
	}
	switch run.Conclusion {
	case "success":
		return r.demoReady(ctx, req, *run)
	case "failure", "timed_out":
		return r.ciFailed(ctx, req, *run)
	}
	return nil // cancelled/skipped: a newer run follows
}

func (r *Runner) demoReady(ctx context.Context, req store.Request, run github.Run) error {
	if done, err := r.Store.Q().HasDemo(ctx, req.ID, req.HeadSHA); err != nil || done {
		return err
	}
	if _, ok, err := r.GitHub.RunArtifact(ctx, run.ID, "demo"); err != nil {
		return err
	} else if !ok {
		return r.stallOnce(ctx, req, "CI passed but made no demo",
			fmt.Sprintf("⚠️ CI passed on PR #%d (request #%d) but there's no demo artifact, so nothing was sent to the client. Is the change outside the app (bot/, docs/)? %s",
				req.PRNumber, req.ID, run.URL))
	}
	if held, err := r.schemaHold(ctx, req); err != nil || held {
		return err
	}
	return r.Store.Tx(ctx, func(q *store.Q) error {
		got, btns, err := r.Lifecycle.DemoReady(ctx, q, req.ID, req.HeadSHA, run.ID)
		var rej *lifecycle.Rejection
		if errors.As(err, &rej) {
			return nil // raced with another reconcile
		}
		if err != nil {
			return err
		}
		r.Log.Info("demo ready", "request", req.ID, "head", req.HeadSHA, "run", run.ID)
		_, err = q.OutboxEnqueue(ctx, fmt.Sprintf("req:%d:demo:%s", got.ID, got.HeadSHA), "demo.send",
			[]byte(mustJSON(DemoJob{RequestID: got.ID, SHA: got.HeadSHA, RunID: run.ID, Buttons: btns})))
		return err
	})
}

func (r *Runner) ciFailed(ctx context.Context, req store.Request, run github.Run) error {
	key := fmt.Sprintf("req:%d:cifail:%d", req.ID, run.ID)
	if st, _, _, err := r.Store.Q().OutboxStatus(ctx, key); err == nil && st != "" {
		return nil // this run's failure was already handled
	}
	var failed []string
	if jobs, err := r.GitHub.RunJobs(ctx, run.ID); err == nil {
		for _, j := range jobs {
			if j.Conclusion == "failure" || j.Conclusion == "timed_out" {
				failed = append(failed, j.Name)
			}
		}
	}
	if len(failed) == 0 {
		failed = []string{"(see the run)"}
	}
	return r.Store.Tx(ctx, func(q *store.Q) error {
		got, fix, err := r.Lifecycle.CIFailed(ctx, q, req.ID, req.HeadSHA)
		var rej *lifecycle.Rejection
		if errors.As(err, &rej) {
			return nil
		}
		if err != nil {
			return err
		}
		if fix {
			body := fmt.Sprintf("@claude CI failed on %.7s in: %s.\n\nRead the failing job logs (%s), fix the cause in this PR, and keep or add the regression tests. Don't weaken or delete tests to make them pass.\n\n(Automatic fix request %d of %d from gopal-bot.)",
				got.HeadSHA, strings.Join(failed, ", "), run.URL, got.CIFixAttempts, lifecycle.MaxCIFixes)
			if _, err := q.OutboxEnqueue(ctx, key, "gh.comment", []byte(mustJSON(CommentJob{Number: got.PRNumber, Body: body}))); err != nil {
				return err
			}
			return r.notifyAdmin(ctx, q, key+":note", fmt.Sprintf("🔁 CI failed on PR #%d (%s); asked Claude to fix it (%d/%d). %s",
				got.PRNumber, strings.Join(failed, ", "), got.CIFixAttempts, lifecycle.MaxCIFixes, run.URL))
		}
		if _, err := q.OutboxEnqueue(ctx, key, "noop", []byte(`{}`)); err != nil { // mark handled
			return err
		}
		if err := r.notifyAdmin(ctx, q, key+":note", fmt.Sprintf("🛑 CI still failing on PR #%d after %d automatic fixes (%s). Request #%d is waiting for you: fix it or comment @claude on the PR. %s",
			got.PRNumber, lifecycle.MaxCIFixes, strings.Join(failed, ", "), got.ID, run.URL)); err != nil {
			return err
		}
		return r.tellCreator(ctx, q, got, key+":client", "Isme thoda aur time lagega, Harshit dekh raha hai.")
	})
}

// onMerged: the PR is merged. Merged by the ship job: nothing to do here. Merged by hand
// on GitHub: release it the same way (Harshit's choice, 2026-11-30): tag → releasing.
func (r *Runner) onMerged(ctx context.Context, req store.Request, pr github.PR) error {
	if req.State == "releasing" || req.MergeSHA != "" {
		return r.checkRelease(ctx, req)
	}
	r.Log.Info("PR merged outside the bot", "request", req.ID, "pr", pr.Number)
	return r.enqueueOnce(ctx, fmt.Sprintf("req:%d:release:%s", req.ID, pr.MergeCommitSHA), "gh.release",
		ReleaseJob{RequestID: req.ID, MergeSHA: pr.MergeCommitSHA, ByHand: true})
}

func (r *Runner) checkRelease(ctx context.Context, req store.Request) error {
	if req.Tag == "" {
		return nil
	}
	rel, ok, err := r.GitHub.ReleaseByTag(ctx, req.Tag)
	if err != nil || !ok {
		return err
	}
	return r.Store.Tx(ctx, func(q *store.Q) error {
		got, next, err := r.Lifecycle.Released(ctx, q, req.ID, rel.URL)
		var rej *lifecycle.Rejection
		if errors.As(err, &rej) {
			return nil
		}
		if err != nil {
			return err
		}
		r.Log.Info("released", "request", got.ID, "tag", got.Tag)
		if err := r.tellCreator(ctx, q, got, fmt.Sprintf("req:%d:released", got.ID),
			fmt.Sprintf("✅ Naya version %s aa gaya: %s\n\nApp me Settings kholiye, Updates me \"Check for Updates\" dabaiye, phir \"Download & Install\".", got.Tag, got.Title)); err != nil {
			return err
		}
		if err := r.notifyAdmin(ctx, q, fmt.Sprintf("req:%d:released:note", got.ID),
			fmt.Sprintf("🎉 %s released for request #%d %q: %s", got.Tag, got.ID, got.Title, rel.URL)); err != nil {
			return err
		}
		if next != nil {
			return r.startBuild(ctx, q, *next, true)
		}
		return nil
	})
}

// stallOnce marks the request stalled (once per reason) and tells Harshit.
func (r *Runner) stallOnce(ctx context.Context, req store.Request, reason, note string) error {
	if req.Stalled == reason {
		return nil
	}
	return r.Store.Tx(ctx, func(q *store.Q) error {
		if err := r.Lifecycle.Stall(ctx, q, req.ID, reason); err != nil {
			return err
		}
		return r.notifyAdmin(ctx, q, fmt.Sprintf("req:%d:stall:%s:%d", req.ID, strings.ReplaceAll(reason, " ", "_"), r.Store.Now().Unix()/3600), note)
	})
}

func (r *Runner) enqueueOnce(ctx context.Context, key, kind string, payload any) error {
	_, err := r.Store.Q().OutboxEnqueue(ctx, key, kind, []byte(mustJSON(payload)))
	if err == nil {
		poke(r.wakeOutbox)
	}
	return err
}

// tellCreator messages the person who asked for the request.
func (r *Runner) tellCreator(ctx context.Context, q *store.Q, req store.Request, key, text string) error {
	u, err := q.UserByID(ctx, req.CreatedBy)
	if err != nil {
		return nil
	}
	_, err = q.OutboxEnqueue(ctx, key, "tg.send_message", []byte(mustJSON(SendText{ChatID: u.TgUserID, UserID: u.ID, Text: text})))
	return err
}
