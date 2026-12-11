package github

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// M6: following a request's PR through CI, demo, merge, tag and release.

type User struct {
	Login string `json:"login"`
	Type  string `json:"type"` // "User" | "Bot"
}

type PR struct {
	Number         int64     `json:"number"`
	URL            string    `json:"html_url"`
	State          string    `json:"state"` // open | closed
	Title          string    `json:"title"`
	Body           string    `json:"body"`
	User           User      `json:"user"`
	MergedAt       time.Time `json:"merged_at"`
	MergeCommitSHA string    `json:"merge_commit_sha"`
	Mergeable      *bool     `json:"mergeable"` // nil while GitHub is still computing it
	MergeableState string    `json:"mergeable_state"`
	Head           struct {
		SHA string `json:"sha"`
		Ref string `json:"ref"`
	} `json:"head"`
}

func (p PR) Merged() bool { return !p.MergedAt.IsZero() }

// ListPRs returns the most recently updated PRs (open and closed), newest first.
func (c *Client) ListPRs(ctx context.Context) ([]PR, error) {
	var prs []PR
	err := c.api(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/pulls?state=all&sort=updated&direction=desc&per_page=50", c.Repo), nil, &prs)
	return prs, err
}

func (c *Client) GetPR(ctx context.Context, number int64) (PR, error) {
	var p PR
	err := c.api(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/pulls/%d", c.Repo, number), nil, &p)
	return p, err
}

// PRFiles lists the paths a PR changes (up to 300).
func (c *Client) PRFiles(ctx context.Context, number int64) ([]string, error) {
	var out []string
	for page := 1; page <= 3; page++ {
		var files []struct {
			Filename string `json:"filename"`
		}
		if err := c.api(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/pulls/%d/files?per_page=100&page=%d", c.Repo, number, page), nil, &files); err != nil {
			return nil, err
		}
		for _, f := range files {
			out = append(out, f.Filename)
		}
		if len(files) < 100 {
			break
		}
	}
	return out, nil
}

// PRPatch is the diff of one file in a PR (ok=false if the PR doesn't change it; the
// patch is "" when GitHub leaves it out, e.g. for a very large diff).
func (c *Client) PRPatch(ctx context.Context, number int64, path string) (string, bool, error) {
	for page := 1; page <= 3; page++ {
		var files []struct {
			Filename string `json:"filename"`
			Patch    string `json:"patch"`
		}
		if err := c.api(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/pulls/%d/files?per_page=100&page=%d", c.Repo, number, page), nil, &files); err != nil {
			return "", false, err
		}
		for _, f := range files {
			if f.Filename == path {
				return f.Patch, true, nil
			}
		}
		if len(files) < 100 {
			break
		}
	}
	return "", false, nil
}

type Run struct {
	ID         int64     `json:"id"`
	Event      string    `json:"event"`
	Status     string    `json:"status"`     // queued | in_progress | completed
	Conclusion string    `json:"conclusion"` // success | failure | cancelled | …
	HeadSHA    string    `json:"head_sha"`
	URL        string    `json:"html_url"`
	CreatedAt  time.Time `json:"created_at"`
}

// RunsForSHA lists a workflow's runs for one commit, newest first.
func (c *Client) RunsForSHA(ctx context.Context, workflowFile, sha string) ([]Run, error) {
	var out struct {
		Runs []Run `json:"workflow_runs"`
	}
	err := c.api(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/actions/workflows/%s/runs?head_sha=%s&per_page=20",
		c.Repo, url.PathEscape(workflowFile), url.QueryEscape(sha)), nil, &out)
	return out.Runs, err
}

type Job struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	URL        string `json:"html_url"`
}

func (c *Client) RunJobs(ctx context.Context, runID int64) ([]Job, error) {
	var out struct {
		Jobs []Job `json:"jobs"`
	}
	err := c.api(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/actions/runs/%d/jobs?per_page=50", c.Repo, runID), nil, &out)
	return out.Jobs, err
}

type Artifact struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Expired bool   `json:"expired"`
}

// RunArtifact finds a run's artifact by name (ok=false if there's none).
func (c *Client) RunArtifact(ctx context.Context, runID int64, name string) (Artifact, bool, error) {
	var out struct {
		Artifacts []Artifact `json:"artifacts"`
	}
	if err := c.api(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/actions/runs/%d/artifacts?name=%s", c.Repo, runID, url.QueryEscape(name)), nil, &out); err != nil {
		return Artifact{}, false, err
	}
	for _, a := range out.Artifacts {
		if a.Name == name && !a.Expired {
			return a, true, nil
		}
	}
	return Artifact{}, false, nil
}

// MaxArtifactBytes caps a downloaded artifact zip.
const MaxArtifactBytes = 64 << 20

// DownloadArtifact fetches an artifact's zip. GitHub answers with a redirect to a
// short-lived storage URL; Go's client follows it and drops our Authorization header
// on the way, as it should.
func (c *Client) DownloadArtifact(ctx context.Context, id int64) ([]byte, error) {
	tok, err := c.installationToken(ctx)
	if err != nil {
		return nil, err
	}
	path := fmt.Sprintf("/repos/%s/actions/artifacts/%d/zip", c.Repo, id)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base()+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "token "+tok)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := c.http().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return nil, &APIError{Method: http.MethodGet, Path: path, Status: resp.StatusCode, Message: "artifact download failed"}
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, MaxArtifactBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxArtifactBytes {
		return nil, errors.New("artifact larger than 64 MB")
	}
	return b, nil
}

type Comment struct {
	ID        int64     `json:"id"`
	Body      string    `json:"body"`
	User      User      `json:"user"`
	URL       string    `json:"html_url"`
	CreatedAt time.Time `json:"created_at"`
}

// Comments lists an issue's or PR's conversation comments (oldest first, up to 100).
func (c *Client) Comments(ctx context.Context, number int64) ([]Comment, error) {
	var out []Comment
	err := c.api(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/issues/%d/comments?per_page=100", c.Repo, number), nil, &out)
	return out, err
}

func (c *Client) CreateComment(ctx context.Context, number int64, body string) (Comment, error) {
	var out Comment
	err := c.api(ctx, http.MethodPost, fmt.Sprintf("/repos/%s/issues/%d/comments", c.Repo, number), map[string]string{"body": body}, &out)
	return out, err
}

// ErrHeadMoved: the PR's head isn't the commit we were asked to merge.
var ErrHeadMoved = errors.New("PR head moved since it was approved")

// Merge squash-merges a PR, but only if its head is still sha (GitHub checks this
// atomically: 409 if it moved). Returns the merge commit.
func (c *Client) Merge(ctx context.Context, number int64, sha, title string) (string, error) {
	var out struct {
		SHA    string `json:"sha"`
		Merged bool   `json:"merged"`
	}
	err := c.api(ctx, http.MethodPut, fmt.Sprintf("/repos/%s/pulls/%d/merge", c.Repo, number),
		map[string]string{"sha": sha, "merge_method": "squash", "commit_title": title}, &out)
	var ae *APIError
	if errors.As(err, &ae) && ae.Status == http.StatusConflict {
		return "", ErrHeadMoved
	}
	if err != nil {
		return "", err
	}
	if !out.Merged {
		return "", errors.New("GitHub did not merge the PR")
	}
	return out.SHA, nil
}

// Tags lists the repo's tag names (up to 300, newest pages first as GitHub returns them).
func (c *Client) Tags(ctx context.Context) ([]string, error) {
	var out []string
	for page := 1; page <= 3; page++ {
		var tags []struct {
			Name string `json:"name"`
		}
		if err := c.api(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/tags?per_page=100&page=%d", c.Repo, page), nil, &tags); err != nil {
			return nil, err
		}
		for _, t := range tags {
			out = append(out, t.Name)
		}
		if len(tags) < 100 {
			break
		}
	}
	return out, nil
}

// CreateTag points a new tag at a commit. Done with the App's token, it triggers the
// release workflow (build-windows.yml runs on v* tags). An existing tag on the same
// commit counts as success (a retried job).
func (c *Client) CreateTag(ctx context.Context, tag, sha string) error {
	err := c.api(ctx, http.MethodPost, fmt.Sprintf("/repos/%s/git/refs", c.Repo), map[string]string{"ref": "refs/tags/" + tag, "sha": sha}, nil)
	var ae *APIError
	if errors.As(err, &ae) && ae.Status == http.StatusUnprocessableEntity && strings.Contains(ae.Message, "already exists") {
		var ref struct {
			Object struct {
				SHA string `json:"sha"`
			} `json:"object"`
		}
		if gerr := c.api(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/git/ref/tags/%s", c.Repo, url.PathEscape(tag)), nil, &ref); gerr == nil && ref.Object.SHA == sha {
			return nil
		}
		return fmt.Errorf("tag %s already exists on another commit", tag)
	}
	return err
}

type Release struct {
	URL    string `json:"html_url"`
	Draft  bool   `json:"draft"`
	Assets []struct {
		Name string `json:"name"`
	} `json:"assets"`
}

// ReleaseByTag returns the published release for a tag (ok=false until it exists).
func (c *Client) ReleaseByTag(ctx context.Context, tag string) (Release, bool, error) {
	var r Release
	err := c.api(ctx, http.MethodGet, fmt.Sprintf("/repos/%s/releases/tags/%s", c.Repo, url.PathEscape(tag)), nil, &r)
	var ae *APIError
	if errors.As(err, &ae) && ae.Status == http.StatusNotFound {
		return Release{}, false, nil
	}
	if err != nil {
		return Release{}, false, err
	}
	return r, !r.Draft, nil
}
