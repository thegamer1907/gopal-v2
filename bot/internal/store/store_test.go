package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestMigrateIsIdempotentOnExistingFile(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sub", "bot.db")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Q().UpsertUser(ctx, 1, "admin", "H"); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s2, err := Open(ctx, path) // migrations must skip already-applied ids
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if n, _ := s2.Q().Count(ctx, "users"); n != 1 {
		t.Fatalf("data lost across reopen: users=%d", n)
	}
}

func TestUsersUpsertAndUnknown(t *testing.T) {
	ctx := context.Background()
	q := open(t).Q()
	if _, err := q.UpsertUser(ctx, 10, "client", "Papa"); err != nil {
		t.Fatal(err)
	}
	u, err := q.UpsertUser(ctx, 10, "client", "") // empty name keeps the old one
	if err != nil || u.Name != "Papa" || u.Role != "client" {
		t.Fatalf("got %+v, %v", u, err)
	}
	if _, err := q.UserByTgID(ctx, 99); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("unknown user: want ErrNoRows, got %v", err)
	}
}

func TestInboxDedupeAndOrder(t *testing.T) {
	ctx := context.Background()
	q := open(t).Q()
	for _, k := range []string{"tg:1", "tg:2", "tg:1"} {
		if _, err := q.InboxAdd(ctx, "telegram", k, []byte(k)); err != nil {
			t.Fatal(err)
		}
	}
	ins, _ := q.InboxAdd(ctx, "telegram", "tg:2", nil)
	if ins {
		t.Fatal("duplicate key reported as inserted")
	}
	items, err := q.InboxPending(ctx, 10)
	if err != nil || len(items) != 2 || items[0].DedupeKey != "tg:1" || items[1].DedupeKey != "tg:2" {
		t.Fatalf("pending = %+v, %v", items, err)
	}
	if err := q.InboxDone(ctx, items[0].ID); err != nil {
		t.Fatal(err)
	}
	items, _ = q.InboxPending(ctx, 10)
	if len(items) != 1 {
		t.Fatalf("want 1 pending after done, got %d", len(items))
	}
}

func TestInboxPoisonIsParked(t *testing.T) {
	ctx := context.Background()
	q := open(t).Q()
	q.InboxAdd(ctx, "telegram", "tg:1", []byte("x"))
	items, _ := q.InboxPending(ctx, 1)
	for i := 1; i <= 3; i++ {
		parked, err := q.InboxFailed(ctx, items[0].ID, errors.New("boom"), 3)
		if err != nil {
			t.Fatal(err)
		}
		if parked != (i == 3) {
			t.Fatalf("attempt %d parked=%v", i, parked)
		}
	}
	if left, _ := q.InboxPending(ctx, 1); len(left) != 0 {
		t.Fatal("poison item still pending")
	}
}

func TestOutboxIdempotencyAndScheduling(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	now := time.UnixMilli(1_000_000)
	s.Now = func() time.Time { return now }
	q := s.Q()

	if ins, _ := q.OutboxEnqueue(ctx, "k1", "tg.send_message", []byte("{}")); !ins {
		t.Fatal("first enqueue not inserted")
	}
	if ins, _ := q.OutboxEnqueue(ctx, "k1", "tg.send_message", []byte("{}")); ins {
		t.Fatal("second enqueue with same key inserted")
	}
	due, _ := q.OutboxDue(ctx, 10)
	if len(due) != 1 {
		t.Fatalf("want 1 due, got %d", len(due))
	}
	if err := q.OutboxRetry(ctx, due[0].ID, now.Add(time.Minute), errors.New("503")); err != nil {
		t.Fatal(err)
	}
	if due, _ = q.OutboxDue(ctx, 10); len(due) != 0 {
		t.Fatal("retry-scheduled item should not be due yet")
	}
	now = now.Add(time.Minute)
	if due, _ = q.OutboxDue(ctx, 10); len(due) != 1 || due[0].Attempts != 1 {
		t.Fatalf("want due again with attempts=1, got %+v", due)
	}
	if err := q.OutboxDone(ctx, due[0].ID, []byte(`{"ok":true}`)); err != nil {
		t.Fatal(err)
	}
	st, att, le, err := q.OutboxStatus(ctx, "k1")
	if err != nil || st != "done" || att != 2 || le != "" {
		t.Fatalf("status=%s attempts=%d lastErr=%q err=%v", st, att, le, err)
	}
}

func TestTxRollsBack(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	err := s.Tx(ctx, func(q *Q) error {
		q.InboxAdd(ctx, "telegram", "tg:1", nil)
		q.OutboxEnqueue(ctx, "k", "x", nil)
		return errors.New("crash")
	})
	if err == nil {
		t.Fatal("want error")
	}
	for _, tbl := range []string{"inbox", "outbox"} {
		if n, _ := s.Q().Count(ctx, tbl); n != 0 {
			t.Fatalf("%s has %d rows after rollback", tbl, n)
		}
	}
}

func TestMessagesSummariesUsage(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	q := s.Q()
	u, _ := q.UpsertUser(ctx, 10, "client", "")
	var ids []int64
	for i, dir := range []string{"in", "out", "in"} {
		id, err := q.AddMessage(ctx, Message{UserID: u.ID, Direction: dir, TgChatID: 10, Kind: "text", Text: string(rune('a' + i))})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if got, _ := q.LatestAnswerableInbound(ctx, u.ID); got != ids[2] {
		t.Fatalf("LatestAnswerableInbound = %d, want %d", got, ids[2])
	}
	vid, _ := q.AddMessage(ctx, Message{UserID: u.ID, Direction: "in", TgChatID: 10, Kind: "voice", FileID: "F", VoiceSecs: 12})
	if got, _ := q.LatestAnswerableInbound(ctx, u.ID); got != ids[2] {
		t.Fatalf("an untranscribed voice note must not count yet: %d", got)
	}
	if err := q.SetTranscript(ctx, vid, "sales report kaise", "hi-IN"); err != nil {
		t.Fatal(err)
	}
	if got, _ := q.LatestAnswerableInbound(ctx, u.ID); got != vid {
		t.Fatalf("a transcribed voice note counts: %d", got)
	}
	vm, err := q.MessageByID(ctx, vid)
	if err != nil || vm.Text != "sales report kaise" || vm.Lang != "hi-IN" || vm.FileID != "F" || vm.VoiceSecs != 12 {
		t.Fatalf("MessageByID = %+v, %v", vm, err)
	}
	ms, err := q.MessagesAfter(ctx, u.ID, ids[0])
	if err != nil || len(ms) != 3 || ms[0].Text != "b" || ms[1].Direction != "in" || ms[2].Kind != "voice" || ms[2].Text != "sales report kaise" {
		t.Fatalf("MessagesAfter = %+v, %v", ms, err)
	}
	if txt, upto, _ := q.LatestSummary(ctx, u.ID); txt != "" || upto != 0 {
		t.Fatal("no summary expected yet")
	}
	q.AddSummary(ctx, u.ID, ids[0], "s1")
	q.AddSummary(ctx, u.ID, ids[1], "s2")
	if txt, upto, _ := q.LatestSummary(ctx, u.ID); txt != "s2" || upto != ids[1] {
		t.Fatalf("LatestSummary = %q %d", txt, upto)
	}
	q.AddUsage(ctx, LLMUsage{Route: "respond", Model: "m", UserID: u.ID, InputTokens: 10, OutputTokens: 5, CacheRead: 100, CostUSD: 0.01})
	q.AddUsage(ctx, LLMUsage{Route: "summarize", Model: "m", InputTokens: 1, OutputTokens: 1, CostUSD: 0.002})
	calls, tokens, cost, err := q.UsageSince(ctx, time.UnixMilli(0))
	if err != nil || calls != 2 || tokens != 117 || cost < 0.0119 || cost > 0.0121 {
		t.Fatalf("UsageSince = %d %d %f %v", calls, tokens, cost, err)
	}
}

func TestSettings(t *testing.T) {
	ctx := context.Background()
	q := open(t).Q()
	if _, ok, err := q.Setting(ctx, "x"); ok || err != nil {
		t.Fatalf("unset: ok=%v err=%v", ok, err)
	}
	q.SetSetting(ctx, "x", "1")
	q.SetSetting(ctx, "x", "2")
	if v, ok, _ := q.Setting(ctx, "x"); !ok || v != "2" {
		t.Fatalf("got %q %v", v, ok)
	}
}

func TestMediaRowsAndAnswerable(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	q := s.Q()
	u, _ := q.UpsertUser(ctx, 1, "client", "P")
	m1, _ := q.AddMessage(ctx, Message{UserID: u.ID, Direction: "in", TgChatID: 1, Kind: "text", Text: "hi"})
	photo, _ := q.AddMessage(ctx, Message{UserID: u.ID, Direction: "in", TgChatID: 1, Kind: "photo", FileID: "f", MediaStatus: "pending"})
	if id, _ := q.LatestAnswerableInbound(ctx, u.ID); id != m1 {
		t.Fatalf("pending photo must not be answerable yet: %d", id)
	}
	a, err := q.AddMedia(ctx, Media{SHA256: "abc", Kind: "image", Mime: "image/jpeg", Bytes: 10, LocalPath: "abc.jpg"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := q.AddMedia(ctx, Media{SHA256: "abc", Kind: "image", Mime: "image/jpeg", Bytes: 10, LocalPath: "abc.jpg"})
	if err != nil || b.ID != a.ID {
		t.Fatalf("same sha must return the same row: %d vs %d (%v)", a.ID, b.ID, err)
	}
	if err := q.SetMessageMedia(ctx, photo, a.ID, "ready", ""); err != nil {
		t.Fatal(err)
	}
	got, _ := q.MessageByID(ctx, photo)
	if got.MediaID != a.ID || got.MediaStatus != "ready" || got.At.IsZero() {
		t.Fatalf("message %+v", got)
	}
	if id, _ := q.LatestAnswerableInbound(ctx, u.ID); id != photo {
		t.Fatalf("ready photo must be answerable: %d", id)
	}
	big, _ := q.AddMessage(ctx, Message{UserID: u.ID, Direction: "in", TgChatID: 1, Kind: "document", MediaStatus: "too_big"})
	if id, _ := q.LatestAnswerableInbound(ctx, u.ID); id == big {
		t.Fatal("a too-big file gets a fixed reply, not a turn, so it must not supersede")
	}
}

// Migration 13 rebuilds confirmations to allow spec_more. A database at migration 12
// (the bot as deployed before bundling) must keep every confirmation row, still
// enforce the kind list, and accept the new kind.
func TestMigration13KeepsConfirmations(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "bot.db")
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	all := migrations
	migrations = migrationsUpTo(all, 12)
	if migrations[len(migrations)-1].id != 12 {
		t.Fatalf("expected migration 12 last, got %d", migrations[len(migrations)-1].id)
	}
	err = migrate(ctx, db)
	migrations = all
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`INSERT INTO users (tg_user_id, role, name, created_at) VALUES (1, 'client', 'P', 0)`,
		`INSERT INTO requests (created_by, state, title, created_at, updated_at) VALUES (1, 'spec_pending_ok', 'T', 0, 0)`,
		`INSERT INTO confirmations (token, request_id, kind, bound_to, tg_chat_id, tg_message_id, expires_at, used_at, used_by)
		 VALUES ('tokA', 1, 'spec_ok', '1', 5, 6, 1000, NULL, NULL), ('tokB', 1, 'cancel_ok', '1', 5, 6, 1000, 900, 1)`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO confirmations (token, request_id, kind, bound_to, expires_at) VALUES ('x', 1, 'spec_more', '1', 1)`); err == nil {
		t.Fatal("migration 12 schema should reject spec_more")
	}
	db.Close()

	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	q := s.Q()
	a, err := q.ConfirmationByToken(ctx, "tokA")
	if err != nil || a.Kind != "spec_ok" || a.BoundTo != "1" || a.Used || a.ExpiresAt.UnixMilli() != 1000 {
		t.Fatalf("tokA after migration: %+v %v", a, err)
	}
	if b, err := q.ConfirmationByToken(ctx, "tokB"); err != nil || !b.Used || b.Kind != "cancel_ok" {
		t.Fatalf("tokB after migration: %+v %v", b, err)
	}
	if err := q.AddConfirmation(ctx, Confirmation{Token: "tokC", RequestID: 1, Kind: "spec_more", BoundTo: "1", ExpiresAt: time.UnixMilli(2000)}); err != nil {
		t.Fatalf("spec_more after migration: %v", err)
	}
	if err := q.AddConfirmation(ctx, Confirmation{Token: "tokD", RequestID: 1, Kind: "bogus", BoundTo: "1", ExpiresAt: time.UnixMilli(2000)}); err == nil {
		t.Fatal("kind CHECK lost in the rebuild")
	}
}

// migrationsUpTo is the migrations list as a database built before migration id+1 had it.
func migrationsUpTo(all []migration, id int) []migration {
	var out []migration
	for _, m := range all {
		if m.id <= id {
			out = append(out, m)
		}
	}
	return out
}

// Migration 14 gives every database its own instance ID: an existing database gets one
// and keeps its rows, the ID survives a reopen, and two databases never share one.
func TestMigration14InstanceID(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "bot.db")
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	all := migrations
	migrations = migrationsUpTo(all, 13)
	err = migrate(ctx, db)
	migrations = all
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO settings(key, value) VALUES ('other', 'kept')`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.Q().InstanceID(ctx)
	if err != nil || len(id) != 12 {
		t.Fatalf("instance id %q %v", id, err)
	}
	if v, ok, _ := s.Q().Setting(ctx, "other"); !ok || v != "kept" {
		t.Fatalf("settings row lost: %q %v", v, ok)
	}
	s.Close()

	s, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := s.Q().InstanceID(ctx)
	s.Close()
	if again != id {
		t.Fatalf("instance id changed on reopen: %q → %q", id, again)
	}

	other, err := Open(ctx, filepath.Join(t.TempDir(), "other.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if oid, _ := other.Q().InstanceID(ctx); oid == id {
		t.Fatalf("two databases share instance id %q", id)
	}
}

// Migration 15 rebuilds requests (new states) with foreign keys off. Every row and its
// children survive, ids and the id sequence are kept, and foreign keys are on and
// enforced afterwards.
func TestMigration15KeepsRequests(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "bot.db")
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	all := migrations
	migrations = migrationsUpTo(all, 14)
	err = migrate(ctx, db)
	migrations = all
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`INSERT INTO users (tg_user_id, role, name, created_at) VALUES (1, 'client', 'P', 0)`,
		`INSERT INTO requests (created_by, state, title, spec_version, issue_number, issue_url, created_at, updated_at,
			pr_number, pr_url, head_sha, stalled, admin_approved_sha, tag) VALUES
			(1, 'released', 'Old', 2, 8, 'u8', 10, 20, 9, 'p9', 'abc', '', 'abc', 'v0.15.4'),
			(1, 'building', 'Now', 1, 10, 'u10', 30, 40, 11, 'p11', 'def', 'waiting', '', ''),
			(1, 'draft', 'Gone', 1, NULL, '', 50, 50, 0, '', '', '', '', '')`,
		`DELETE FROM requests WHERE id = 3`, // the sequence is now ahead of MAX(id)
		`INSERT INTO spec_versions (request_id, version, spec, created_at) VALUES (1, 2, '{}', 0), (2, 1, '{}', 0)`,
		`INSERT INTO confirmations (token, request_id, kind, bound_to, expires_at) VALUES ('tok', 2, 'ship_ok', 'def', 1000)`,
		`INSERT INTO demos (request_id, head_sha, run_id, sent_at) VALUES (1, 'abc', 5, 0)`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if _, err := db.ExecContext(ctx, `UPDATE requests SET state = 'planning' WHERE id = 2`); err == nil {
		t.Fatal("migration 14 schema should reject planning")
	}
	db.Close()

	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	q := s.Q()
	old, err := q.RequestByID(ctx, 1)
	if err != nil || old.State != "released" || old.Title != "Old" || old.SpecVersion != 2 || old.IssueNumber != 8 || old.PRNumber != 9 ||
		old.HeadSHA != "abc" || old.AdminApprovedSHA != "abc" || old.Tag != "v0.15.4" || old.PlanCommentID != 0 || old.SchemaApproved {
		t.Fatalf("request 1: %+v %v", old, err)
	}
	now, err := q.RequestByID(ctx, 2)
	if err != nil || now.State != "building" || now.Stalled != "waiting" || now.UpdatedAt.UnixMilli() != 40 {
		t.Fatalf("request 2: %+v %v", now, err)
	}
	if c, err := q.ConfirmationByToken(ctx, "tok"); err != nil || c.RequestID != 2 {
		t.Fatalf("confirmation: %+v %v", c, err)
	}
	if done, _ := q.HasDemo(ctx, 1, "abc"); !done {
		t.Fatal("demo row lost")
	}
	// The new states and columns work.
	if err := q.SetRequestState(ctx, 2, "awaiting_harshit"); err != nil {
		t.Fatal(err)
	}
	if err := q.SetRequestBuild(ctx, 2, map[string]any{"plan_comment_id": 77, "schema_approved": true}); err != nil {
		t.Fatal(err)
	}
	if x, _ := q.RequestByID(ctx, 2); x.PlanCommentID != 77 || !x.SchemaApproved {
		t.Fatalf("new columns: %+v", x)
	}
	if active, ok, _ := q.ActiveRequest(ctx); !ok || active.ID != 2 {
		t.Fatalf("awaiting_harshit holds the build slot: %+v %v", active, ok)
	}
	if err := q.AddConfirmation(ctx, Confirmation{Token: "p", RequestID: 2, Kind: "plan_answer", BoundTo: "item:1:0", ExpiresAt: time.UnixMilli(1)}); err != nil {
		t.Fatalf("plan_answer kind: %v", err)
	}
	// A deleted id isn't reused.
	id, err := q.InsertRequest(ctx, 1, "New")
	if err != nil || id != 4 {
		t.Fatalf("new id %d %v, want 4", id, err)
	}
	// Foreign keys are back on, and still point at requests.
	var fk int
	if err := s.db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d %v", fk, err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO spec_versions (request_id, version, spec, created_at) VALUES (99, 1, '{}', 0)`); err == nil {
		t.Fatal("spec_versions accepted a missing request")
	}
	if _, err := q.AddPlanItem(ctx, PlanItem{RequestID: 99, PlanCommentID: 1, N: 1, Kind: "question", Text: "q"}); err == nil {
		t.Fatal("plan_items accepted a missing request")
	}
}

func TestPlanItems(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	q := s.Q()
	u, _ := q.UpsertUser(ctx, 1, "admin", "H")
	rid, _ := q.InsertRequest(ctx, u.ID, "T")
	id, err := q.AddPlanItem(ctx, PlanItem{RequestID: rid, PlanCommentID: 5, N: 1, Kind: "question", Text: "q", Options: []string{"a", "b"}, Recommended: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.PlanItemByMessage(ctx, 7, 70); !errors.Is(err, ErrNoPlanItem) {
		t.Fatalf("unsent item found: %v", err)
	}
	if err := q.SetPlanItemMessage(ctx, id, 7, 70); err != nil {
		t.Fatal(err)
	}
	if err := q.AnswerPlanItem(ctx, id, "b", false); err != nil {
		t.Fatal(err)
	}
	p, err := q.PlanItemByMessage(ctx, 7, 70)
	if err != nil || p.ID != id || p.Answer != "b" || !p.Answered() || len(p.Options) != 2 || p.Recommended != 1 {
		t.Fatalf("%+v %v", p, err)
	}
	if items, _ := q.PlanItemsOf(ctx, rid, 5); len(items) != 1 {
		t.Fatalf("items %+v", items)
	}
	// Tokens of one item are used up without touching another's.
	q.AddConfirmation(ctx, Confirmation{Token: "a", RequestID: rid, Kind: "plan_answer", BoundTo: "item:1:0", ExpiresAt: time.UnixMilli(1)})
	q.AddConfirmation(ctx, Confirmation{Token: "b", RequestID: rid, Kind: "plan_answer", BoundTo: "item:12:0", ExpiresAt: time.UnixMilli(1)})
	if err := q.UseConfirmationsBound(ctx, rid, 0, "plan_answer", "item:1:"); err != nil {
		t.Fatal(err)
	}
	a, _ := q.ConfirmationByToken(ctx, "a")
	b, _ := q.ConfirmationByToken(ctx, "b")
	if !a.Used || b.Used {
		t.Fatalf("a used %v, b used %v", a.Used, b.Used)
	}
}

// Migration 16 adds plan_notes and plan_header_msg to an existing database.
func TestMigration16AddsPlanNotes(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "bot.db")
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	all := migrations
	migrations = migrationsUpTo(all, 15)
	err = migrate(ctx, db)
	migrations = all
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`INSERT INTO users (tg_user_id, role, name, created_at) VALUES (1, 'admin', 'H', 0)`,
		`INSERT INTO requests (created_by, state, title, created_at, updated_at, plan_comment_id, schema_approved) VALUES (1, 'awaiting_harshit', 'T', 0, 0, 7, 1)`,
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	db.Close()
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	q := s.Q()
	x, err := q.RequestByID(ctx, 1)
	if err != nil || x.State != "awaiting_harshit" || x.PlanCommentID != 7 || !x.SchemaApproved || x.PlanNotes != "" || x.PlanHeaderMsg != 0 {
		t.Fatalf("%+v %v", x, err)
	}
	if err := q.SetRequestBuild(ctx, 1, map[string]any{"plan_notes": "n", "plan_header_msg": 55}); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := q.RequestByPlanHeader(ctx, 55); err != nil || !ok || got.ID != 1 || got.PlanNotes != "n" {
		t.Fatalf("%+v %v %v", got, ok, err)
	}
	if _, ok, _ := q.RequestByPlanHeader(ctx, 0); ok {
		t.Fatal("message 0 matched a request")
	}
}
