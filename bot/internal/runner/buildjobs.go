package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/thegamer1907/gopal-v2/bot/internal/demo"
	"github.com/thegamer1907/gopal-v2/bot/internal/github"
	"github.com/thegamer1907/gopal-v2/bot/internal/lifecycle"
	"github.com/thegamer1907/gopal-v2/bot/internal/store"
	"github.com/thegamer1907/gopal-v2/bot/internal/telegram"
)

// DemoJob ("demo.send"): fetch CI's demo for a head and queue the messages that show it.
type DemoJob struct {
	RequestID int64             `json:"request_id"`
	SHA       string            `json:"sha"`
	RunID     int64             `json:"run_id"`
	Buttons   lifecycle.Buttons `json:"buttons"`
}

// PhotosJob ("tg.send_photos"): an album of up to 10 pictures stored on disk.
type PhotosJob struct {
	ChatID   int64    `json:"chat_id"`
	UserID   int64    `json:"user_id"`
	Paths    []string `json:"paths"` // relative to MediaDir
	Captions []string `json:"captions"`
}

// CommentJob ("gh.comment"): a comment on an issue or PR.
type CommentJob struct {
	Number int64  `json:"number"`
	Body   string `json:"body"`
}

// ShipJob ("gh.ship"): the client tapped 🚀 on SHA: guards, merge, tag.
type ShipJob struct {
	RequestID int64  `json:"request_id"`
	SHA       string `json:"sha"`
}

// ReleaseJob ("gh.release"): tag a merge Harshit did by hand, like a ship.
type ReleaseJob struct {
	RequestID int64  `json:"request_id"`
	MergeSHA  string `json:"merge_sha"`
	ByHand    bool   `json:"by_hand"`
}

func decode[T any](it store.OutboxItem) (T, *outcome) {
	var v T
	if err := json.Unmarshal(it.Payload, &v); err != nil {
		return v, &outcome{err: fmt.Errorf("decode payload: %w", err), permanent: true}
	}
	return v, nil
}

func (r *Runner) ghFail(err error) outcome {
	return outcome{err: err, permanent: !r.GitHubRetryable(err)}
}

// ---- demo ----

func (r *Runner) sendDemo(ctx context.Context, it store.OutboxItem) outcome {
	job, bad := decode[DemoJob](it)
	if bad != nil {
		return *bad
	}
	q := r.Store.Q()
	req, err := q.RequestByID(ctx, job.RequestID)
	if err != nil {
		return outcome{err: err, permanent: true}
	}
	if req.HeadSHA != job.SHA || req.State != "demo_sent" {
		return outcome{result: []byte(`{"skipped":"head moved or state changed"}`)}
	}
	giveUp := func(q *store.Q) error {
		return r.notifyAdmin(ctx, q, it.Key+":dead", fmt.Sprintf("⚠️ Couldn't send the demo for request #%d (PR #%d) to the client. CI run: %s",
			req.ID, req.PRNumber, req.PRURL))
	}
	art, ok, err := r.GitHub.RunArtifact(ctx, job.RunID, "demo")
	if err != nil {
		o := r.ghFail(err)
		o.onDead = giveUp
		return o
	}
	if !ok {
		return outcome{err: errors.New("demo artifact gone"), permanent: true, onDead: giveUp}
	}
	zipBytes, err := r.GitHub.DownloadArtifact(ctx, art.ID)
	if err != nil {
		o := r.ghFail(err)
		o.onDead = giveUp
		return o
	}
	d, err := demo.Unzip(zipBytes)
	if err != nil {
		return outcome{err: err, permanent: true, onDead: giveUp}
	}
	pr, err := r.GitHub.GetPR(ctx, req.PRNumber)
	if err != nil {
		o := r.ghFail(err)
		o.onDead = giveUp
		return o
	}
	summary := demo.ForClient(pr.Body)
	notes := clip(demo.ForHarshit(pr.Body), 2500) // Harshit's copy only

	// Save the pictures: the album jobs read them from disk (payloads stay small).
	dir := filepath.Join("demos", fmt.Sprintf("%d-%.7s", req.ID, job.SHA))
	var pics []struct {
		path    string
		caption [2]string // client, admin
	}
	for i, s := range d.Shots {
		for _, side := range []struct {
			name string
			png  []byte
			cap  [2]string
		}{
			{"before", s.Before, [2]string{"Pehle: " + s.Title, "Before: " + s.Title}},
			{"after", s.After, [2]string{"Ab: " + s.Title, "After: " + s.Title}},
		} {
			if side.png == nil {
				continue
			}
			rel := filepath.Join(dir, fmt.Sprintf("%02d-%s.png", i+1, side.name))
			if err := writeFileAtomic(filepath.Join(r.MediaDir, rel), side.png); err != nil {
				return outcome{err: err, onDead: giveUp}
			}
			pics = append(pics, struct {
				path    string
				caption [2]string
			}{rel, side.cap})
		}
	}

	return outcome{
		result: []byte(mustJSON(map[string]any{"shots": len(d.Shots), "source": d.Source})),
		onDone: func(q *store.Q) error {
			creator, err := q.UserByID(ctx, req.CreatedBy)
			if err != nil {
				return err
			}
			admin, _ := r.adminUser(ctx, q)
			n := 0
			enqueue := func(kind string, payload any) error {
				n++
				_, err := q.OutboxEnqueue(ctx, fmt.Sprintf("%s:%02d", it.Key, n), kind, []byte(mustJSON(payload)))
				return err
			}
			albums := func(chatID, userID int64, who int) error {
				for start := 0; start < len(pics); start += 10 {
					end := min(start+10, len(pics))
					job := PhotosJob{ChatID: chatID, UserID: userID}
					for _, p := range pics[start:end] {
						job.Paths = append(job.Paths, p.path)
						job.Captions = append(job.Captions, p.caption[who])
					}
					if err := enqueue("tg.send_photos", job); err != nil {
						return err
					}
				}
				return nil
			}
			client := creator.Role == "client"

			// For whoever asked: the summary, the pictures, a voice note, then the buttons.
			intro := fmt.Sprintf("✨ Aapka kaam taiyaar hai: %s", req.Title)
			if summary.Roman != "" {
				intro += "\n\n" + summary.Roman
			}
			intro += "\n\nNeeche pehle aur ab ki photo dekhiye."
			question := "Ye naya version theek hai?"
			rows := [][]telegram.Button{{{Text: "🚀 Haan, naya version bhejo", Data: tapPrefix + job.Buttons["ship_ok"]}},
				{{Text: "✏️ Badlav chahiye", Data: tapPrefix + job.Buttons["ship_change"]}}}
			who := 0
			if !client {
				intro = fmt.Sprintf("✨ Ready: %s (PR #%d)\n\n%s", req.Title, req.PRNumber, summary.Roman)
				if notes != "" {
					intro += "\n\nFor Harshit:\n" + notes
				}
				question = "Ship it?"
				rows = [][]telegram.Button{{{Text: "🚀 Ship", Data: tapPrefix + job.Buttons["ship_ok"]}},
					{{Text: "✏️ Changes", Data: tapPrefix + job.Buttons["ship_change"]}}}
				who = 1
			}
			if err := enqueue("tg.send_message", SendText{ChatID: creator.TgUserID, UserID: creator.ID, Text: intro}); err != nil {
				return err
			}
			if err := albums(creator.TgUserID, creator.ID, who); err != nil {
				return err
			}
			if client && r.Voice != nil && summary.Devanagari != "" {
				if err := enqueue("tg.send_voice", SpeakJob{ChatID: creator.TgUserID, UserID: creator.ID, Text: summary.Devanagari, Lang: "hi-IN"}); err != nil {
					return err
				}
			}
			if err := enqueue("tg.send_buttons", SendButtonsJob{ChatID: creator.TgUserID, UserID: creator.ID, Text: question, Rows: rows,
				Tokens: tokensOf(job.Buttons)}); err != nil {
				return err
			}

			// Harshit's copy of a client demo: where the screen list came from and any
			// problems, so a confusing demo is caught early.
			if client && admin.ID != 0 {
				note := fmt.Sprintf("📸 Demo sent to the client for request #%d %q, PR #%d (%.7s): %s\nScreens from: %s (%d shown).",
					req.ID, req.Title, req.PRNumber, job.SHA, req.PRURL, d.Source, len(d.Shots))
				if summary.Roman == "" {
					note += "\n⚠️ The PR has no \"For the client\" summary; he got a generic line."
				}
				if len(d.Notes) > 0 {
					note += "\nNotes: " + strings.Join(d.Notes, "; ")
				}
				if notes != "" {
					note += "\n\nFor Harshit:\n" + notes
				}
				if err := enqueue("tg.send_message", SendText{ChatID: admin.TgUserID, UserID: admin.ID, Text: note}); err != nil {
					return err
				}
				return albums(admin.TgUserID, admin.ID, 1)
			}
			return nil
		},
	}
}

func (r *Runner) sendPhotos(ctx context.Context, it store.OutboxItem) outcome {
	job, bad := decode[PhotosJob](it)
	if bad != nil {
		return *bad
	}
	photos := make([]telegram.Photo, 0, len(job.Paths))
	for i, p := range job.Paths {
		b, err := os.ReadFile(filepath.Join(r.MediaDir, p))
		if err != nil {
			return outcome{err: err, permanent: true}
		}
		photos = append(photos, telegram.Photo{PNG: b, Caption: job.Captions[i]})
	}
	id, err := r.Sender.SendPhotos(ctx, job.ChatID, photos)
	if err != nil {
		return outcome{err: err, permanent: !r.Retryable(err)}
	}
	return outcome{
		result: []byte(mustJSON(map[string]int64{"message_id": id})),
		onDone: func(q *store.Q) error {
			_, err := q.AddMessage(ctx, store.Message{UserID: job.UserID, Direction: "out", TgChatID: job.ChatID, TgMessageID: id,
				Kind: "photo", Text: "[demo photos: " + strings.Join(job.Captions, ", ") + "]"})
			return err
		},
	}
}

func (r *Runner) postComment(ctx context.Context, it store.OutboxItem) outcome {
	job, bad := decode[CommentJob](it)
	if bad != nil {
		return *bad
	}
	if r.GitHub == nil {
		return outcome{err: errors.New("GitHub not configured"), permanent: true}
	}
	c, err := r.GitHub.CreateComment(ctx, job.Number, job.Body)
	if err != nil {
		return r.ghFail(err)
	}
	return outcome{result: []byte(mustJSON(map[string]any{"comment": c.ID}))}
}

// ---- ship ----

// shipGuards are the checks before merging what the client approved (DESIGN §7.2 T14).
// It returns "" when it's safe to merge, or why not (and whether the PR needs Claude
// again rather than Harshit).
func (r *Runner) shipGuards(ctx context.Context, req store.Request, pr github.PR, sha string) (reason string, toBuilding bool, err error) {
	switch {
	case pr.State != "open":
		return fmt.Sprintf("PR #%d isn't open", pr.Number), false, nil
	case pr.Head.SHA != sha:
		return "the PR changed after the demo", true, nil
	case pr.Mergeable == nil:
		return "", false, errRetryLater
	case !*pr.Mergeable:
		return "the PR conflicts with main", true, nil
	}
	runs, err := r.GitHub.RunsForSHA(ctx, CIWorkflow, sha)
	if err != nil {
		return "", false, err
	}
	green := false
	for _, run := range runs {
		if run.Event == "pull_request" || run.Event == "workflow_dispatch" {
			green = run.Status == "completed" && run.Conclusion == "success"
			break
		}
	}
	if !green {
		return "CI isn't green on the version shown", false, nil
	}
	files, err := r.GitHub.PRFiles(ctx, pr.Number)
	if err != nil {
		return "", false, err
	}
	for _, f := range files {
		if (strings.HasPrefix(f, "bot/") || strings.HasPrefix(f, ".github/")) && req.AdminApprovedSHA != sha {
			return fmt.Sprintf("it changes %s (bot or CI files): needs /approve %d from Harshit", f, req.ID), false, nil
		}
	}
	if f := schemaFile(files); f != "" && !req.SchemaApproved && req.AdminApprovedSHA != sha {
		return fmt.Sprintf("it changes the database (%s) without Harshit's approval: needs /approve %d", f, req.ID), false, nil
	}
	return "", false, nil
}

var errRetryLater = errors.New("GitHub is still computing whether the PR can merge")

func (r *Runner) ship(ctx context.Context, it store.OutboxItem) outcome {
	job, bad := decode[ShipJob](it)
	if bad != nil {
		return *bad
	}
	req, err := r.Store.Q().RequestByID(ctx, job.RequestID)
	if err != nil {
		return outcome{err: err, permanent: true}
	}
	if req.State != "shipping" || req.ShipSHA != job.SHA {
		return outcome{result: []byte(`{"skipped":true}`)}
	}
	pr, err := r.GitHub.GetPR(ctx, req.PRNumber)
	if err != nil {
		return r.ghFail(err)
	}
	mergeSHA := ""
	if pr.Merged() { // merged on an earlier attempt that then failed to tag
		mergeSHA = pr.MergeCommitSHA
	} else {
		reason, toBuilding, err := r.shipGuards(ctx, req, pr, job.SHA)
		if errors.Is(err, errRetryLater) {
			return outcome{err: err, maxAttempts: 12, retryAfter: 15e9}
		}
		if err != nil {
			return r.ghFail(err)
		}
		if reason != "" {
			return r.shipBlocked(ctx, req, reason, toBuilding)
		}
		mergeSHA, err = r.GitHub.Merge(ctx, pr.Number, job.SHA, fmt.Sprintf("%s (#%d)", strings.TrimPrefix(pr.Title, "[bot] "), pr.Number))
		if errors.Is(err, github.ErrHeadMoved) {
			return r.shipBlocked(ctx, req, "the PR changed while merging", true)
		}
		if err != nil {
			return r.ghFail(err)
		}
		r.Log.Info("merged", "request", req.ID, "pr", pr.Number, "merge", mergeSHA)
	}
	return r.tagRelease(ctx, it, req, mergeSHA, false)
}

// shipBlocked: a guard failed. Back to demo_sent (Harshit: /approve, or wait for CI) or
// building (Claude must update the PR); both told.
func (r *Runner) shipBlocked(ctx context.Context, req store.Request, reason string, toBuilding bool) outcome {
	return outcome{
		result: []byte(mustJSON(map[string]string{"blocked": reason})),
		onDone: func(q *store.Q) error {
			got, err := r.Lifecycle.ShipFailed(ctx, q, req.ID, toBuilding, reason)
			if err != nil {
				return err
			}
			key := fmt.Sprintf("req:%d:shipblocked:%.7s", req.ID, req.ShipSHA)
			if toBuilding && reason == "the PR conflicts with main" {
				if _, err := q.OutboxEnqueue(ctx, key+":rebase", "gh.comment", []byte(mustJSON(CommentJob{Number: got.PRNumber,
					Body: "@claude this PR now conflicts with main. Please rebase it on main and resolve the conflicts, keeping the requested behaviour and its tests."}))); err != nil {
					return err
				}
			}
			if err := r.notifyAdmin(ctx, q, key, fmt.Sprintf("⏸ Not shipped: request #%d %q (PR #%d): %s.", got.ID, got.Title, got.PRNumber, reason)); err != nil {
				return err
			}
			return r.tellCreator(ctx, q, got, key+":client", "Isme thoda aur time lagega, Harshit dekh raha hai. Naya version taiyaar hote hi bataunga.")
		},
	}
}

// tagRelease is the end of a ship (or of Harshit's hand merge): tag the merge with the
// next patch version (which starts build-windows.yml) and move to releasing. The tag is
// saved before it's created, so a retry reuses it instead of skipping a version.
func (r *Runner) tagRelease(ctx context.Context, it store.OutboxItem, req store.Request, mergeSHA string, byHand bool) outcome {
	tag := req.Tag
	if tag == "" {
		tags, err := r.GitHub.Tags(ctx)
		if err != nil {
			return r.ghFail(err)
		}
		tag = github.NextPatchTag(tags)
		if err := r.Store.Q().SetRequestBuild(ctx, req.ID, map[string]any{"tag": tag, "merge_sha": mergeSHA}); err != nil {
			return outcome{err: err}
		}
	}
	if err := r.GitHub.CreateTag(ctx, tag, mergeSHA); err != nil {
		return r.ghFail(err)
	}
	r.Log.Info("tagged", "request", req.ID, "tag", tag, "merge", mergeSHA)
	actor := "bot"
	if byHand {
		actor = "harshit"
	}
	return outcome{
		result: []byte(mustJSON(map[string]string{"tag": tag, "merge": mergeSHA})),
		onDone: func(q *store.Q) error {
			got, err := r.Lifecycle.Merged(ctx, q, req.ID, mergeSHA, tag, actor)
			if err != nil {
				return err
			}
			key := fmt.Sprintf("req:%d:tagged", got.ID)
			admin := fmt.Sprintf("🚢 Merged PR #%d and tagged %s for request #%d %q; the Windows build is running.", got.PRNumber, tag, got.ID, got.Title)
			client := "🚀 Naya version ban raha hai. Taiyaar hote hi bataunga (10-15 minute)."
			if byHand {
				admin = fmt.Sprintf("🚢 You merged PR #%d by hand: tagged %s for request #%d %q; the Windows build is running.", got.PRNumber, tag, got.ID, got.Title)
				client = fmt.Sprintf("Harshit ne ye kaam pakka kar diya: %s. Naya version ban raha hai, taiyaar hote hi bataunga.", got.Title)
			}
			if err := r.notifyAdmin(ctx, q, key, admin); err != nil {
				return err
			}
			return r.tellCreator(ctx, q, got, key+":client", client)
		},
	}
}

func (r *Runner) release(ctx context.Context, it store.OutboxItem) outcome {
	job, bad := decode[ReleaseJob](it)
	if bad != nil {
		return *bad
	}
	req, err := r.Store.Q().RequestByID(ctx, job.RequestID)
	if err != nil {
		return outcome{err: err, permanent: true}
	}
	if req.State == "releasing" || req.State == "released" || req.State == "cancelled" {
		return outcome{result: []byte(`{"skipped":true}`)}
	}
	return r.tagRelease(ctx, it, req, job.MergeSHA, job.ByHand)
}
