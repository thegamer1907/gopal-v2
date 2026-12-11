package runner

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/thegamer1907/gopal-v2/bot/internal/demo"
	"github.com/thegamer1907/gopal-v2/bot/internal/github"
	"github.com/thegamer1907/gopal-v2/bot/internal/lifecycle"
	"github.com/thegamer1907/gopal-v2/bot/internal/store"
	"github.com/thegamer1907/gopal-v2/bot/internal/telegram"
)

// Plan first (DESIGN §7.5): Claude's first run on an issue posts a plan comment. The
// reconciler reads it here; a schema change or questions go to Harshit on Telegram, and
// once they're all answered, a "@claude build" comment starts the build with Harshit's
// decisions. A PR that changes migrations without Harshit's ✅ is held before the demo.

// NoPlanAfter: Harshit is told if Claude hasn't posted its plan this long after the issue.
const NoPlanAfter = time.Hour

// SchemaFiles are gopal-v2's migrations: a PR changing one changes the client's database.
var SchemaFiles = []string{"internal/db/migrate.go"}

func schemaFile(files []string) string {
	for _, f := range files {
		if slices.Contains(SchemaFiles, f) {
			return f
		}
	}
	return ""
}

// fromApp: the comment was written with the App's token (Claude in claude.yml, or the
// bot). Anyone can comment on the public repo, so nobody else's comment counts as a plan.
func (r *Runner) fromApp(c github.Comment) bool {
	return c.User.Type == "Bot" && (r.AppLogin == "" || c.User.Login == r.AppLogin)
}

// checkPlan looks on the issue for a plan comment from Claude newer than the last one
// handled. The newest readable plan wins; an unreadable one only counts when there's no
// readable one (so a progress comment that happens to quote the marker can't derail a
// good plan). handled: a plan comment was found and acted on.
func (r *Runner) checkPlan(ctx context.Context, req store.Request) (handled bool, err error) {
	comments, err := r.GitHub.Comments(ctx, req.IssueNumber)
	if err != nil {
		return false, fmt.Errorf("issue comments: %w", err)
	}
	// The watermark moves past every App comment read now, so a later progress comment
	// quoting the marker isn't read as a new (bad) plan.
	var seen int64
	for _, c := range comments {
		if r.fromApp(c) && c.ID > seen {
			seen = c.ID
		}
	}
	var bad *github.Comment
	var badErr error
	for i := len(comments) - 1; i >= 0; i-- {
		c := comments[i]
		if c.ID <= req.PlanCommentID || !r.fromApp(c) {
			continue
		}
		p, ok, perr := lifecycle.ParsePlan(c.Body)
		switch {
		case !ok:
		case perr != nil:
			if bad == nil {
				bad, badErr = &comments[i], perr
			}
		default:
			return true, r.planReceived(ctx, req, c, seen, p)
		}
	}
	if bad != nil {
		return true, r.badPlan(ctx, req, *bad, seen, badErr)
	}
	return false, nil
}

// badPlan: Claude's plan can't be read. Ask it once to post it again; after that, Harshit.
func (r *Runner) badPlan(ctx context.Context, req store.Request, c github.Comment, seen int64, perr error) error {
	key := fmt.Sprintf("req:%d:replan", req.ID)
	st, _, _, err := r.Store.Q().OutboxStatus(ctx, key)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	r.Log.Warn("unreadable plan", "request", req.ID, "comment", c.ID, "err", perr)
	return r.Store.Tx(ctx, func(q *store.Q) error {
		if err := q.SetRequestBuild(ctx, req.ID, map[string]any{"plan_comment_id": seen}); err != nil {
			return err
		}
		if st == "" {
			body := fmt.Sprintf("@claude plan\n\nYour plan comment (%s) couldn't be read: %s.\n\nPost the plan again as a new comment on this issue, in exactly the format from your instructions (the marker line, then one ```json block). Don't build yet.",
				c.URL, perr)
			if _, err := q.OutboxEnqueue(ctx, key, "gh.comment", []byte(mustJSON(CommentJob{Number: req.IssueNumber, Body: body}))); err != nil {
				return err
			}
			return r.notifyAdmin(ctx, q, key+":note", fmt.Sprintf("🔁 Claude's plan for request #%d couldn't be read (%s); asked it to post it again. %s", req.ID, perr, c.URL))
		}
		if err := r.Lifecycle.Stall(ctx, q, req.ID, "Claude's plan couldn't be read"); err != nil {
			return err
		}
		return r.notifyAdmin(ctx, q, fmt.Sprintf("req:%d:badplan:%d", req.ID, c.ID),
			fmt.Sprintf("🛑 Claude's plan for request #%d %q still can't be read (%s). Fix it on the issue, or comment \"@claude build\" there to build without a plan: %s",
				req.ID, req.Title, perr, c.URL))
	})
}

// planReceived acts on plan comment c; seen (≥ c.ID) is the newest App comment read,
// stored as the request's plan watermark.
func (r *Runner) planReceived(ctx context.Context, req store.Request, c github.Comment, seen int64, p lifecycle.Plan) error {
	return r.Store.Tx(ctx, func(q *store.Q) error {
		out, err := r.Lifecycle.PlanReceived(ctx, q, req.ID, seen, p)
		var rej *lifecycle.Rejection
		if errors.As(err, &rej) {
			return nil // raced with another reconcile
		}
		if err != nil {
			return err
		}
		got := out.Request
		r.Log.Info("plan received", "request", got.ID, "comment", c.ID, "items", p.Items(), "state", got.State)
		key := fmt.Sprintf("req:%d:plan:%d", got.ID, c.ID)
		switch {
		case out.Build:
			if err := r.notifyAdmin(ctx, q, key+":note", fmt.Sprintf("🧭 Claude's plan for request #%d %q: no database change and no questions, so it's building now.\n\n%s%s\n\n%s",
				got.ID, got.Title, clip(p.Summary, 1500), assumptionsText(p.Assumptions, 1500), c.URL)); err != nil {
				return err
			}
			return r.enqueueBuild(ctx, q, got, nil)
		case len(out.Prompts) > 0:
			return r.askPlan(ctx, q, got, c, p, out.Prompts)
		default: // an empty plan during the build changes nothing
			return r.notifyAdmin(ctx, q, key+":note", fmt.Sprintf("🧭 Claude posted another plan for request #%d with nothing to decide: %s", got.ID, c.URL))
		}
	})
}

// askPlan sends Harshit the plan's items, one message each, and tells the client once.
func (r *Runner) askPlan(ctx context.Context, q *store.Q, req store.Request, c github.Comment, p lifecycle.Plan, prompts []lifecycle.PlanPrompt) error {
	admin, err := r.adminUser(ctx, q)
	if err != nil {
		r.Log.Error("no admin to ask the plan", "err", err)
		return r.Lifecycle.Stall(ctx, q, req.ID, "plan questions, but no admin to ask")
	}
	key := fmt.Sprintf("req:%d:plan:%d", req.ID, c.ID)
	n := len(prompts)
	header := fmt.Sprintf("🧭 Claude's plan for request #%d %q needs you before it builds.\n\n%s%s\n\nPlan: %s\n\nAnswer each of the %d message(s) below: tap a button, or reply to the message with your own words. Claude starts building once all are answered.",
		req.ID, req.Title, clip(p.Summary, 1200), assumptionsText(p.Assumptions, 1500), c.URL, n)
	if len(p.Assumptions) > 0 {
		header += " To change any of Claude's own calls, or add an instruction, reply to this message first."
	}
	if _, err := q.OutboxEnqueue(ctx, key+":ask", "tg.send_message", []byte(mustJSON(SendText{ChatID: admin.TgUserID, UserID: admin.ID, Text: header,
		PlanHeaderFor: req.ID}))); err != nil {
		return err
	}
	var items []store.PlanItem
	for _, pp := range prompts {
		items = append(items, pp.Item)
	}
	for _, pp := range prompts {
		text, rows := planItemMessage(items, pp)
		job := SendButtonsJob{ChatID: admin.TgUserID, UserID: admin.ID, Text: text, Rows: rows, Tokens: pp.Tokens, PlanItemID: pp.Item.ID}
		if _, err := q.OutboxEnqueue(ctx, fmt.Sprintf("%s:item:%d", key, pp.Item.N), "tg.send_buttons", []byte(mustJSON(job))); err != nil {
			return err
		}
	}
	if u, err := q.UserByID(ctx, req.CreatedBy); err == nil && u.Role == "client" {
		_, err := q.OutboxEnqueue(ctx, fmt.Sprintf("req:%d:awaitclient", req.ID), "tg.send_message", []byte(mustJSON(SendText{
			ChatID: u.TgUserID, UserID: u.ID, Text: "Ek-do cheezein Harshit se confirm kar raha hoon, phir kaam aage badhega."})))
		return err
	}
	return nil
}

// assumptionsText lists the calls Claude made itself (for Harshit's messages).
func assumptionsText(as []string, max int) string {
	if len(as) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\nClaude decided these itself (not blocking):")
	for _, a := range as {
		b.WriteString("\n• " + clip(a, 300))
	}
	return clip(b.String(), max)
}

// pickStats is how often Harshit went with Claude's recommendation: the signal for
// whether the plan still asks questions Claude could have answered itself.
func pickStats(items []store.PlanItem) (same, of int) {
	for _, it := range items {
		if it.Kind != "question" || it.Recommended < 0 || it.Recommended >= len(it.Options) {
			continue
		}
		of++
		if it.Answer == it.Options[it.Recommended] {
			same++
		}
	}
	return same, of
}

// itemLabel names an item in messages: "the database change", or "Q2".
func itemLabel(items []store.PlanItem, it store.PlanItem) string {
	if it.Kind == "schema" {
		return "the database change"
	}
	n := 0
	for _, x := range items {
		if x.Kind == "question" {
			n++
		}
		if x.ID == it.ID {
			break
		}
	}
	return fmt.Sprintf("Q%d", n)
}

// planItemMessage is one item's message: the schema change with [✅ Approve], or a
// question with its options numbered and one button per number (⭐ = Claude's pick).
func planItemMessage(items []store.PlanItem, pp lifecycle.PlanPrompt) (string, [][]telegram.Button) {
	it := pp.Item
	if it.Kind == "schema" {
		text := fmt.Sprintf("🗄 Database change\n\n%s\n\nTap ✅ to approve it as proposed, or reply to this message with what to do instead (the PR's migration then comes back to you for /approve).",
			clip(it.Text, 3000))
		return text, [][]telegram.Button{{{Text: "✅ Approve", Data: tapPrefix + pp.Tokens[0]}}}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "❓ %s. %s\n", itemLabel(items, it), clip(it.Text, 1500))
	var row []telegram.Button
	for i, o := range it.Options {
		label := fmt.Sprint(i + 1)
		fmt.Fprintf(&b, "\n%d. %s", i+1, clip(o, 400))
		if i == it.Recommended {
			b.WriteString(" (Claude's pick)")
			label += " ⭐"
		}
		if i < len(pp.Tokens) {
			row = append(row, telegram.Button{Text: label, Data: tapPrefix + pp.Tokens[i]})
		}
	}
	b.WriteString("\n\nTap a number, or reply to this message with your own answer.")
	return b.String(), [][]telegram.Button{row}
}

// planAnswered follows up on an answer: an acknowledgement, and once every item is
// answered, the build comment and a word to the client.
func (r *Runner) planAnswered(ctx context.Context, q *store.Q, key string, chatID int64, admin store.User, pa lifecycle.PlanAnswer) error {
	left := 0
	for _, it := range pa.Items {
		if !it.Answered() {
			left++
		}
	}
	msg := fmt.Sprintf("Noted for %s: %s", itemLabel(pa.Items, pa.Item), clip(pa.Item.Answer, 300))
	if pa.Done {
		msg += fmt.Sprintf("\n\n✅ All answered. Claude is building request #%d now.", pa.Request.ID)
		if same, of := pickStats(pa.Items); of > 0 {
			msg += fmt.Sprintf(" You went with Claude's pick on %d of %d question(s).", same, of)
		}
	} else {
		msg += fmt.Sprintf("\n%d left.", left)
	}
	if _, err := q.OutboxEnqueue(ctx, key+":ack", "tg.send_message", []byte(mustJSON(SendText{ChatID: chatID, UserID: admin.ID, Text: msg}))); err != nil {
		return err
	}
	if !pa.Done {
		return nil
	}
	if err := r.enqueueBuild(ctx, q, pa.Request, pa.Items); err != nil {
		return err
	}
	if u, err := q.UserByID(ctx, pa.Request.CreatedBy); err == nil && u.Role == "client" {
		_, err := q.OutboxEnqueue(ctx, fmt.Sprintf("req:%d:plandone:%d", pa.Request.ID, pa.Request.PlanCommentID), "tg.send_message", []byte(mustJSON(SendText{
			ChatID: u.TgUserID, UserID: u.ID, Text: "Harshit ne confirm kar diya, ab kaam aage badh raha hai. Taiyaar hone par bataunga."})))
		return err
	}
	return nil
}

// answerPlanText records Harshit's own words (a typed or spoken reply) as an item's answer.
func (r *Runner) answerPlanText(ctx context.Context, q *store.Q, key string, chatID int64, admin store.User, itemID int64, text string) error {
	pa, err := r.Lifecycle.AnswerPlan(ctx, q, itemID, text, false, fmt.Sprintf("admin:%d", admin.ID))
	var rej *lifecycle.Rejection
	if errors.As(err, &rej) {
		_, err := q.OutboxEnqueue(ctx, key+":ack", "tg.send_message", []byte(mustJSON(SendText{ChatID: chatID, UserID: admin.ID,
			Text: fmt.Sprintf("That question is closed (%s). To change something now, comment @claude on the PR or issue.", rej.Reason)})))
		return err
	}
	if err != nil {
		return err
	}
	return r.planAnswered(ctx, q, key, chatID, admin, pa)
}

// addPlanNote records Harshit's reply to the plan header as a note for the build.
func (r *Runner) addPlanNote(ctx context.Context, q *store.Q, key string, chatID int64, admin store.User, reqID int64, text string) error {
	ack := "Noted: it goes to Claude with your answers."
	if _, err := r.Lifecycle.AddPlanNote(ctx, q, reqID, text, fmt.Sprintf("admin:%d", admin.ID)); err != nil {
		var rej *lifecycle.Rejection
		if !errors.As(err, &rej) {
			return err
		}
		ack = fmt.Sprintf("That plan is closed (%s). To change something now, comment @claude on the PR or issue.", rej.Reason)
	}
	_, err := q.OutboxEnqueue(ctx, key+":ack", "tg.send_message", []byte(mustJSON(SendText{ChatID: chatID, UserID: admin.ID, Text: ack})))
	return err
}

// enqueueBuild posts "@claude build" (on the PR if there is one, else the issue) with
// Harshit's decisions, once per plan.
func (r *Runner) enqueueBuild(ctx context.Context, q *store.Q, req store.Request, items []store.PlanItem) error {
	target := req.IssueNumber
	if req.PRNumber != 0 {
		target = req.PRNumber
	}
	_, err := q.OutboxEnqueue(ctx, fmt.Sprintf("req:%d:build:%d", req.ID, req.PlanCommentID), "gh.comment",
		[]byte(mustJSON(CommentJob{Number: target, Body: BuildComment(req, items)})))
	return err
}

// BuildComment tells Claude to build, with Harshit's answers to the plan.
func BuildComment(req store.Request, items []store.PlanItem) string {
	var b strings.Builder
	b.WriteString("@claude build\n\n")
	if len(items) == 0 {
		fmt.Fprintf(&b, "Your plan for #%d has no database change and no open questions, so build the issue's spec now, as your plan comment on the issue describes (including its assumptions).", req.IssueNumber)
	} else {
		fmt.Fprintf(&b, "Harshit answered your plan for #%d. Build the issue's spec now, as your plan comment on the issue describes (including its assumptions), following these decisions exactly:\n", req.IssueNumber)
		for _, it := range items {
			if it.Kind == "schema" {
				if it.Approved {
					fmt.Fprintf(&b, "\n- **Database change: approved as proposed.**\n\n%s\n", indent(it.Text))
				} else {
					fmt.Fprintf(&b, "\n- **Database change: not approved as proposed.** Harshit's instruction instead: %q\n\n  What you proposed:\n\n%s\n", it.Answer, indent(it.Text))
				}
				continue
			}
			fmt.Fprintf(&b, "\n- **%s. %s**\n  → %s", itemLabel(items, it), it.Text, it.Answer)
			if !slices.Contains(it.Options, it.Answer) {
				b.WriteString(" (Harshit's own words)")
			}
			b.WriteByte('\n')
		}
	}
	if strings.TrimSpace(req.PlanNotes) != "" {
		b.WriteString("\n**Harshit's notes** (these override your plan's assumptions where they differ):\n")
		for _, l := range strings.Split(strings.TrimSpace(req.PlanNotes), "\n") {
			fmt.Fprintf(&b, "> %s\n", l)
		}
	}
	b.WriteString("\nDon't make any database change beyond what is approved above. If a new question comes up while you build, post a new plan comment on this issue (same format) and stop.")
	return b.String()
}

func indent(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i, l := range lines {
		lines[i] = "  " + l
	}
	return strings.Join(lines, "\n")
}

// clip shortens s to n runes for a Telegram message (4096 at most).
func clip(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

// schemaHold is the backstop before a demo: a PR that changes migrations, with no ✅ on
// a planned schema change and no /approve of this head, isn't shown to the client.
// Harshit gets the migration's diff and the PR's notes, once per head.
func (r *Runner) schemaHold(ctx context.Context, req store.Request) (bool, error) {
	if req.SchemaApproved || req.AdminApprovedSHA == req.HeadSHA {
		return false, nil
	}
	files, err := r.GitHub.PRFiles(ctx, req.PRNumber)
	if err != nil {
		return false, err
	}
	f := schemaFile(files)
	if f == "" {
		return false, nil
	}
	patch, _, err := r.GitHub.PRPatch(ctx, req.PRNumber, f)
	if err != nil {
		return false, err
	}
	pr, err := r.GitHub.GetPR(ctx, req.PRNumber)
	if err != nil {
		return false, err
	}
	if patch == "" {
		patch = "(GitHub didn't include the diff; see the PR)"
	}
	note := fmt.Sprintf("🗄 Demo held: PR #%d for request #%d %q changes the database (%s), and you haven't approved a database change for it. The client hasn't seen anything yet.\n\nThe diff:\n%s",
		req.PRNumber, req.ID, req.Title, f, clip(patch, 2200))
	if h := demo.ForHarshit(pr.Body); h != "" {
		note += "\n\nFor Harshit:\n" + clip(h, 1200)
	}
	note += fmt.Sprintf("\n\n/approve %d sends the demo to the client. %s", req.ID, req.PRURL)
	r.Log.Info("demo held for a schema change", "request", req.ID, "head", req.HeadSHA, "file", f)
	return true, r.Store.Tx(ctx, func(q *store.Q) error {
		if req.Stalled != lifecycle.SchemaHoldReason {
			if err := r.Lifecycle.Stall(ctx, q, req.ID, lifecycle.SchemaHoldReason); err != nil {
				return err
			}
		}
		return r.notifyAdmin(ctx, q, fmt.Sprintf("req:%d:schemahold:%s", req.ID, req.HeadSHA), note)
	})
}
