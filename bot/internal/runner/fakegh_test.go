package runner

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/thegamer1907/gopal-v2/bot/internal/github"
	"github.com/thegamer1907/gopal-v2/bot/internal/telegram"
)

// M6 parts of the fake GitHub (fakeIssues in runner_test.go): an in-memory repo whose
// PRs, CI runs, artifacts, comments, tags and releases the tests script directly.
type fakeBuild struct {
	prs       []github.PR
	files     map[int64][]string
	runs      map[string][]github.Run    // by head sha
	jobs      map[int64][]github.Job     // by run id
	artifacts map[int64][]byte           // demo zip by run id
	comments  []fakeComment              // the bot's comments (CreateComment)
	thread    map[int64][]github.Comment // every comment by issue/PR number, as Comments lists them
	nextID    int64
	patches   map[int64]map[string]string // PR → file → diff
	merges    []string                    // "#pr@sha"
	mergeErr  error
	tags      []string
	tagged    map[string]string // tag → sha
	releases  map[string]github.Release
}

type fakeComment struct {
	number int64
	body   string
}

func (f *fakeIssues) b() *fakeBuild {
	if f.build == nil {
		f.build = &fakeBuild{files: map[int64][]string{}, runs: map[string][]github.Run{}, jobs: map[int64][]github.Job{},
			artifacts: map[int64][]byte{}, tagged: map[string]string{}, releases: map[string]github.Release{},
			thread: map[int64][]github.Comment{}, nextID: 9000, patches: map[int64]map[string]string{}}
	}
	return f.build
}

func (f *fakeIssues) ListPRs(context.Context) ([]github.PR, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]github.PR(nil), f.b().prs...), nil
}

func (f *fakeIssues) GetPR(_ context.Context, n int64) (github.PR, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.b().prs {
		if p.Number == n {
			return p, nil
		}
	}
	return github.PR{}, &github.APIError{Status: 404, Message: "Not Found"}
}

func (f *fakeIssues) PRFiles(_ context.Context, n int64) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.b().files[n], nil
}

func (f *fakeIssues) RunsForSHA(_ context.Context, wf, sha string) ([]github.Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	runs := append([]github.Run(nil), f.b().runs[sha]...)
	sort.Slice(runs, func(i, j int) bool { return runs[i].ID > runs[j].ID }) // newest first
	return runs, nil
}

func (f *fakeIssues) RunJobs(_ context.Context, id int64) ([]github.Job, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.b().jobs[id], nil
}

func (f *fakeIssues) RunArtifact(_ context.Context, id int64, name string) (github.Artifact, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.b().artifacts[id]; ok && name == "demo" {
		return github.Artifact{ID: id, Name: name}, true, nil
	}
	return github.Artifact{}, false, nil
}

func (f *fakeIssues) DownloadArtifact(_ context.Context, id int64) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if z, ok := f.b().artifacts[id]; ok {
		return z, nil
	}
	return nil, errors.New("no such artifact")
}

func (f *fakeIssues) CreateComment(_ context.Context, n int64, body string) (github.Comment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := f.b()
	b.comments = append(b.comments, fakeComment{n, body})
	return b.post(n, appLogin, "Bot", body), nil
}

// appLogin is the App's bot login in tests (Runner.AppLogin): Claude and the bot comment as it.
const appLogin = "gopal-test-bot[bot]"

func (b *fakeBuild) post(n int64, login, typ, body string) github.Comment {
	b.nextID++
	c := github.Comment{ID: b.nextID, Body: body, User: github.User{Login: login, Type: typ}, URL: fmt.Sprintf("https://github.com/o/r/issues/%d#c%d", n, b.nextID)}
	b.thread[n] = append(b.thread[n], c)
	return c
}

// claude posts a comment on the issue/PR as Claude in claude.yml would (the App's login).
func (f *fakeIssues) claude(n int64, body string) github.Comment {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.b().post(n, appLogin, "Bot", body)
}

func (f *fakeIssues) Comments(_ context.Context, n int64) ([]github.Comment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]github.Comment(nil), f.b().thread[n]...), nil
}

func (f *fakeIssues) PRPatch(_ context.Context, n int64, path string) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Contains(f.b().files[n], path) {
		return "", false, nil
	}
	return f.b().patches[n][path], true, nil
}

func (f *fakeIssues) Merge(_ context.Context, n int64, sha, title string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := f.b()
	if b.mergeErr != nil {
		return "", b.mergeErr
	}
	for i, p := range b.prs {
		if p.Number == n {
			if p.Head.SHA != sha {
				return "", github.ErrHeadMoved
			}
			b.prs[i].State = "closed"
			b.prs[i].MergeCommitSHA = "merge-" + sha
			b.prs[i].MergedAt = b.prs[i].MergedAt.AddDate(2000, 0, 0) // non-zero
			b.merges = append(b.merges, "#"+itoa(n)+"@"+sha)
			return "merge-" + sha, nil
		}
	}
	return "", errors.New("no such PR")
}

func (f *fakeIssues) Tags(context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.b().tags...), nil
}

func (f *fakeIssues) CreateTag(_ context.Context, tag, sha string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := f.b()
	if old, ok := b.tagged[tag]; ok && old != sha {
		return errors.New("tag exists on another commit")
	}
	b.tagged[tag] = sha
	b.tags = append(b.tags, tag)
	return nil
}

func (f *fakeIssues) ReleaseByTag(_ context.Context, tag string) (github.Release, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.b().releases[tag]
	return r, ok, nil
}

func itoa(n int64) string {
	const digits = "0123456789"
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{digits[n%10]}, b...)
	}
	return string(b)
}

// albums records SendPhotos calls (captions only).
func (f *fakeTG) SendPhotos(_ context.Context, chatID int64, photos []telegram.Photo) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var caps []string
	for _, p := range photos {
		caps = append(caps, p.Caption)
	}
	f.albums = append(f.albums, fakeAlbum{chatID, caps})
	f.order = append(f.order, "photos")
	return int64(7000 + len(f.albums)), nil
}

type fakeAlbum struct {
	chatID   int64
	captions []string
}
