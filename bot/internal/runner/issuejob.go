package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/thegamer1907/gopal-v2/bot/internal/github"
	"github.com/thegamer1907/gopal-v2/bot/internal/lifecycle"
	"github.com/thegamer1907/gopal-v2/bot/internal/store"
)

// GitHubAPI is the part of the GitHub client the runner uses (fake in tests).
type GitHubAPI interface {
	EnsureLabel(ctx context.Context, l github.Label) error
	FindIssue(ctx context.Context, label, marker string) (github.Issue, bool, error)
	CreateIssue(ctx context.Context, title, body string, labels []string) (github.Issue, error)
	AddLabels(ctx context.Context, number int64, labels ...string) error
	// M6
	ListPRs(ctx context.Context) ([]github.PR, error)
	GetPR(ctx context.Context, number int64) (github.PR, error)
	PRFiles(ctx context.Context, number int64) ([]string, error)
	RunsForSHA(ctx context.Context, workflowFile, sha string) ([]github.Run, error)
	RunJobs(ctx context.Context, runID int64) ([]github.Job, error)
	RunArtifact(ctx context.Context, runID int64, name string) (github.Artifact, bool, error)
	DownloadArtifact(ctx context.Context, id int64) ([]byte, error)
	CreateComment(ctx context.Context, number int64, body string) (github.Comment, error)
	Merge(ctx context.Context, number int64, sha, title string) (string, error)
	Tags(ctx context.Context) ([]string, error)
	CreateTag(ctx context.Context, tag, sha string) error
	ReleaseByTag(ctx context.Context, tag string) (github.Release, bool, error)
}

// Labels: from-client marks every bot issue (and is how we find them again);
// ready-for-claude starts claude.yml. Both are set when the issue is created (the body is
// final by then); a found issue missing ready-for-claude gets it added.
var (
	labelFromClient = github.Label{Name: "from-client", Color: "0e8a16", Description: "Request from the client via gopal-bot"}
	labelReady      = github.Label{Name: "ready-for-claude", Color: "7057ff", Description: "Confirmed spec: Claude Code builds it (claude.yml)"}
)

// issueMarker is the idempotency key in the issue body. The trailing space keeps
// request=1 from matching request=12.
func issueMarker(id int64) string { return fmt.Sprintf("<!-- gopal-bot:request=%d ", id) }

func (r *Runner) createIssue(ctx context.Context, it store.OutboxItem) outcome {
	var job IssueJob
	if err := json.Unmarshal(it.Payload, &job); err != nil {
		return outcome{err: err, permanent: true}
	}
	q := r.Store.Q()
	req, err := q.RequestByID(ctx, job.RequestID)
	if err != nil {
		return outcome{err: err, permanent: true}
	}
	if req.IssueNumber != 0 || req.State == "cancelled" {
		return outcome{result: []byte(`{"skipped":true}`)}
	}
	sv, err := q.SpecVersionOf(ctx, req.ID, req.SpecVersion)
	if err != nil {
		return outcome{err: err, permanent: true}
	}
	spec, err := lifecycle.ParseSpec(sv.Spec)
	if err != nil {
		return outcome{err: err, permanent: true}
	}
	from := "the client"
	if u, err := q.UserByID(ctx, req.CreatedBy); err == nil && u.Role == "admin" {
		from = "Harshit"
	}
	body := IssueBody(req.ID, req.SpecVersion, from, spec)

	if r.GitHub == nil {
		// Not configured yet: hand the spec to the admin so nothing is lost.
		return outcome{
			result: []byte(`{"github":"not configured"}`),
			onDone: func(q *store.Q) error {
				return r.notifyAdmin(ctx, q, fmt.Sprintf("req:%d:issue:manual", req.ID),
					fmt.Sprintf("⚠️ GitHub isn't configured (GITHUB_APP_ID), so no issue was created for request #%d. The spec:\n\n%s\n\n%s",
						req.ID, "[bot] "+spec.Title, body))
			},
		}
	}

	fail := func(err error) outcome {
		return outcome{err: err, permanent: !r.GitHubRetryable(err), onDead: func(q *store.Q) error {
			return r.notifyAdmin(ctx, q, fmt.Sprintf("req:%d:issue:dead", req.ID),
				fmt.Sprintf("⚠️ Couldn't create the GitHub issue for request #%d %q: %v", req.ID, req.Title, err))
		}}
	}
	for _, l := range []github.Label{labelFromClient, labelReady} {
		if err := r.GitHub.EnsureLabel(ctx, l); err != nil {
			return fail(fmt.Errorf("ensure label %s: %w", l.Name, err))
		}
	}
	is, found, err := r.GitHub.FindIssue(ctx, labelFromClient.Name, issueMarker(req.ID))
	if err != nil {
		return fail(fmt.Errorf("look up existing issue: %w", err))
	}
	if !found {
		// Both labels in the one create call: adding ready-for-claude a second later made
		// GitHub log (and send) it twice, starting Claude twice (issues #1 and #4).
		if is, err = r.GitHub.CreateIssue(ctx, "[bot] "+spec.Title, body, []string{labelFromClient.Name, labelReady.Name}); err != nil {
			return fail(fmt.Errorf("create issue: %w", err))
		}
	}
	if !is.HasLabel(labelReady.Name) {
		if err := r.GitHub.AddLabels(ctx, is.Number, labelReady.Name); err != nil {
			return fail(fmt.Errorf("add %s label: %w", labelReady.Name, err))
		}
	}
	r.Log.Info("issue created", "request", req.ID, "issue", is.Number, "reused", found)
	return outcome{
		result: []byte(mustJSON(map[string]any{"issue": is.Number, "url": is.URL})),
		onDone: func(q *store.Q) error {
			if err := q.SetRequestIssue(ctx, req.ID, is.Number, is.URL); err != nil {
				return err
			}
			if err := q.AddRequestEvent(ctx, req.ID, "bot", "issue_created", req.State, req.State,
				mustJSON(map[string]any{"issue": is.Number})); err != nil {
				return err
			}
			return r.notifyAdmin(ctx, q, fmt.Sprintf("req:%d:issue:note", req.ID),
				fmt.Sprintf("🔗 Issue #%d for request #%d %q: %s", is.Number, req.ID, req.Title, is.URL))
		},
	}
}

// IssueBody renders the English spec (DESIGN §8.4). Photos are described, never
// uploaded: the repository is public.
func IssueBody(id int64, version int, from string, s lifecycle.Spec) string {
	var b strings.Builder
	fmt.Fprintf(&b, "## Request #%d (from %s via gopal-bot, spec v%d)\n\n", id, from, version)
	if s.Problem != "" {
		fmt.Fprintf(&b, "**Problem:** %s\n\n", s.Problem)
	}
	fmt.Fprintf(&b, "**What it should do:** %s\n\n", s.DesiredBehavior)
	b.WriteString("### Acceptance criteria\n")
	for _, c := range s.AcceptanceCriteria {
		fmt.Fprintf(&b, "- [ ] %s\n", c)
	}
	if len(s.OutOfScope) > 0 {
		b.WriteString("\n### Out of scope\n")
		for _, c := range s.OutOfScope {
			fmt.Fprintf(&b, "- %s\n", c)
		}
	}
	if len(s.ClientQuotes) > 0 {
		fmt.Fprintf(&b, "\n### %s's words (as received; voice notes are speech-to-text and may contain mistakes)\n", strings.ToUpper(from[:1])+from[1:])
		b.WriteString("> " + strings.Join(s.ClientQuotes, "\n>\n> ") + "\n")
	}
	if s.PhotoNotes != "" {
		fmt.Fprintf(&b, "\n### From the photos sent (described in words; photos aren't uploaded because this repo is public)\n%s\n", s.PhotoNotes)
	}
	fmt.Fprintf(&b, "\n%sspec=%d -->\n", issueMarker(id), version)
	return b.String()
}
