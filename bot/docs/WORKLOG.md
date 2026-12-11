# gopal-bot Work Log

Newest entry on top. Each entry covers what was done, any decisions, what was verified and how, and next steps.

---

## 2026-12-11 — Plan first: audit of the first two real runs, and fewer questions
- **Audit (requests #3/#4, issues #12/#14 → PRs #13/#15 → v0.15.6/v0.15.7, sent by Harshit as admin):**
  - Every step worked: plan about 1 min after ✅, items on Telegram, answers logged, `@claude build` carried
    every decision and Claude followed them (500-char cap, search on notes, Textarea removed).
  - Both schema changes went through ✅. #14 was a breaking `DROP COLUMN`, which Claude flagged as such.
  - Demo → 🚀 → release went through on both.
  - The new `upgrade-snapshot` job committed `v0.15.6.sql` and `v0.15.7.sql` to `main` by itself.
  - The only log warning was the existing "agent replied without the reply tool".
- **Problem:** 9 questions over the two plans, and Harshit took Claude's recommendation on 8. The overruled one was
  the length limit, which was no limit vs 500. Most were settled by conventions (column type, input kind,
  truncation, sorting) or were housekeeping (tests of a reverted feature, an unused component). The one clearly
  worth asking was whether to delete the notes typed on v0.15.6.
- **Tuning (DESIGN §7.5):**
  - claude.yml P2 now asks only when Harshit could reasonably pick differently *and* a wrong call is costly to
    undo, and quotes the real questions that should have been assumptions. Usually 0–2 questions, at most 3.
  - The plan gets an `assumptions` list, shown in the header or the "building now" note, never blocking.
  - A reply to the header is a note: migration 16 adds `plan_notes` and `plan_header_msg`, and the note goes into
    the build comment as "Harshit's notes", overriding the assumptions.
  - Text and voice replies both work.
  - The final ack says how often Harshit took Claude's pick.
- **Tests:**
  - `TestPlanAssumptionsAndNotes` (lifecycle), `TestMigration16AddsPlanNotes` (store).
  - Runner: `TestPlanAssumptionsShownAndHeaderReplyIsANote` and `TestPlanWithOnlyAssumptionsBuildsAndShowsThem`.
  - `go test -race ./...` and vet pass.
- **Not verified for real:** the new prompt's effect is only visible on the next real plans, after it's pushed.
- **Next:** watch the "Claude's pick" line on the next few requests. If it's still mostly N of N, tighten P2 again.

---

## 2026-12-10 — Plan first: schema changes and open questions go to Harshit before the build
- **What went wrong (prod request #2, issue #10 → PR #11 → v0.15.5):** the request needed migration 17
  (`customers.reminder_days`) and had three interpretation calls (due at `>=` vs `>` N days, which order counts,
  the top-10 cap). Claude decided all of them itself and listed them under *For Harshit* in the PR. Harshit never
  saw that section (his demo copy only had the screen list), the demo went to Dad, and Dad shipped it.
- **Why the gap existed:** claude.yml rule 7 ("ask on the issue and stop") was prompt-only, and even a question
  posted there only surfaced as T21's "no PR after 2 h" link. Nothing in code looked at schema changes: the
  `needs-human-review` label in DESIGN T14 and CLAUDE.md was never built, and `shipGuards` only checked `bot/` and
  `.github/`.
- **Fix: plan first (DESIGN §7.5, Harshit's choices: plan every request, buttons + reply, hold the demo):**
  - **New states:** ✅ → `planning`. Claude's label run is now a PLAN phase that posts one comment: the
    `<!-- gopal-bot:plan -->` marker plus JSON (summary, schema change, questions with options).
  - **Plan handling:** the reconciler reads it (App login only, newest readable plan wins).
    - Nothing to decide → `@claude build` at once.
    - Otherwise `awaiting_harshit`: Harshit gets one Telegram message per item, the schema change with
      [✅ Approve] and each question with numbered buttons. A typed or voice reply to the message is the answer.
    - Last answer → `building`, and a `@claude build` comment with every decision.
  - **Backstop:** a PR changing `internal/db/migrate.go` without the ✅ (or `/approve` of that head) is held before
    the demo, and Harshit gets the diff plus *For Harshit*. `shipGuards` refuses it too.
  - **Demo copy:** Harshit's copy of every demo now carries *For Harshit*.
- **Code:**
  - `lifecycle/plan.go`: `ParsePlan`, `PlanReceived`, `AnswerPlan`, `plan_answer` taps.
  - `runner/planjobs.go`: `checkPlan`, `askPlan`, `planAnswered`, `BuildComment`, `schemaHold`, plus the reply
    capture in inbox and voicejob.
  - Store migration 15 rebuilds `requests` (new states) with foreign keys off. The migration runner can now do
    that (`noFK`, `foreign_key_check` before commit, the pragma restored). It also rebuilds `confirmations`
    (`plan_answer`) and adds `plan_items`.
  - GitHub client: `PRPatch`. Telegram: `reply_to_message`. Config: `GITHUB_APP_LOGIN` (default
    `gopal-v2-bot[bot]`). Agent prompt: the two new statuses in the client glossary.
- **claude.yml:** PLAN/BUILD phases chosen by trigger (`issues` label or `@claude plan` → PLAN, with Edit/commit
  tools disallowed); `gh issue comment` allowed; rules 5 and 7 now follow Harshit's decisions; "Open or complete
  the PR" runs after `@claude build` on the issue instead of after the label run.
- **Tests (`go test -race ./...` passes):**
  - `lifecycle/plan_test.go`: parse cases, waiting/answers/client refused/stale buttons, a reply isn't an
    approval, mid-build plan, cancel, `/approve` lifts the hold.
  - `store`: `TestMigration15KeepsRequests` (rows, children, the id sequence and foreign keys survive the
    rebuild), `TestPlanItems`.
  - `runner/plan_test.go`: the full Telegram/GitHub flow, a stranger's plan ignored, an empty plan builds, a bad
    plan asks once then stalls, no plan after 1 h, a voice reply, a readable plan wins over a quoted marker, the
    build comment goes to the PR, and **request #2 replayed**. That last test fails with the hold disabled (the
    request reaches `demo_sent`, as on prod) and passes with it.
  - **Changed on purpose:** T4/T5 now go to `planning`, so tests that expected `building` after ✅ were updated,
    and the `building` helpers now go through an empty plan.
- **Not verified for real:**
  - The PLAN phase needs this claude.yml on `main`, and the new bot deployed.
  - actionlint wasn't run (the download was blocked); the YAML was parsed with Ruby, and the quoting is balanced.
  - No phone test of the buttons and the reply capture.
- **Also fixed:** v0.15.5 changed `migrate.go` but had no upgrade snapshot, since the bot tags releases and the
  snapshot step was manual. The snapshot is backfilled, and `build-windows.yml`'s new `upgrade-snapshot` job adds
  one on every tag that changes migrations (root `docs/DECISIONS.md`, 2026-12-10).
- **Next steps:**
  1. Harshit: push to `main` (claude.yml and the bot together), `make prod-up` once CI's image is built, with no
     request mid-build.
  2. One real test request that needs a column, watching plan → Telegram → answers → build → PR → demo.
  3. Run actionlint on claude.yml and build-windows.yml.
  4. Check the `upgrade-snapshot` job on the next release that changes migrations.

---

## 2026-12-09 — Prod's request #1 took over dev's old issue #1 (fixed)
- **What Dad saw:** his first real request ("Add Delivery # range filter to Sales Report") was told "issue
  created, PR created", but nothing new appeared on GitHub, and the numbers were wrong.
- **Cause:** the prod database started fresh, so his request was **#1**. The issue job's crash-safety look-up
  searched for the hidden marker `gopal-bot:request=1`, found the dev bot's closed **issue #1** (30 Nov), and reused
  it. Reconcile then found PR #2 (merged) as its PR, saw it merged, and the "merged by hand" path started a release:
  it set `merge_sha` and tag `v0.15.4` on the request, and creating the tag failed with **403**. Nothing was created
  or changed on GitHub: issue #1 already had both labels, so the Claude action didn't run.
- **Why the 403 (likely):** the tag pointed at PR #2's old merge commit, whose workflow files differ from `main`,
  and the App has no `workflows` permission. The App still has contents:write and there are no tag rulesets.
  Real releases tag the latest merge on `main` (as v0.15.2 did), so they're unaffected.
- **Fix:** migration 14 stores a random `instance_id` per database in `settings`, and the marker is now
  `<!-- gopal-bot:db=<instance_id> request=N `, so another database's issues (or any old-style marker) are never
  reused. Tests: `TestIssueFromAnotherDatabaseIsNotReused` (fails before the fix: old marker and another
  database's ID, same request number) and `TestMigration14InstanceID` (an existing DB gets an ID and keeps its rows,
  the ID survives a reopen, two DBs differ). `TestMigration13KeepsConfirmations` now builds the "before" schema
  with migrations up to 12 by ID instead of dropping the last one, since 13 is no longer last. The golden issue
  bodies changed only in the marker line.
- **Prod data:** the bot was stopped while the fix was built. Request #1's wrong issue, PR, head, merge and tag
  fields were cleared after a database copy, and a fresh issue job was queued for it, so Dad doesn't have to
  confirm again (he already tapped ✅ on that spec).
- **Noticed, not fixed:** two voice notes in a row get one combined answer, then the second one logs
  `outbox effect dead … no user message to answer`. Harmless noise.

## 2026-12-01 (night) — Prod moved to an Ampere A1 VM
- **New server:** A1 capacity freed up, so prod now runs on **VM.Standard.A1.Flex** (aarch64, 1 OCPU, 6 GB, no
  swap) at **129.146.163.174** → `https://129-146-163-174.sslip.io`. `ssh gopal-prod` now points there. Harshit
  deleted the E2.1.Micro VM (161.153.93.51) before the switch; its database was empty, so nothing was copied.
- **Setup:** the runbook's steps, all in one pass: Docker, the 80/443 rule before the REJECT, rpcbind off, the
  repo, `secrets/` at 711 with the key owned by 10001, and an empty `.env` that Harshit filled in himself, keeping
  both webhook secrets.
- **Start-up:** `make prod-up` pulled CI's **arm64** image automatically. Caddy got the certificate (this time
  with the tls-alpn-01 challenge), and the bot moved the Telegram webhook to the new host (nothing was pending).
- **Verified:** Harshit's test message (`POST /tg/…` → 200, then the agent replied); the GitHub App URL updated
  and a redelivery returned 204 on both sides; `/healthz` ok from the Mac.

---

## 2026-12-01 (evening) — M8 live on Oracle Cloud
**Server:** Oracle Always Free **VM.Standard.E2.1.Micro** (x86, 1 GB RAM plus 2 GB swap, Ubuntu 24.04), because
A1 was out of capacity (Harshit may move to A1 later; the image is multi-arch).
- **Address:** `161.153.93.51`, reached on the Mac as `ssh gopal-prod` (`~/.ssh/config`, key at
  `~/.ssh/gopal-oracle.key`).
- **Network:** a wizard-made VCN with a public subnet; the security list allows 22, 80 and 443. The VM's iptables
  allow 80/443, with the rule placed **before** Oracle's REJECT, and the rules are saved.
- **Hardening:** rpcbind is disabled, so only 22, 80 and 443 listen. Password SSH is off, and unattended security
  upgrades are on.

**Image built in CI, not on the server:** compiling on the E2.1.Micro took 15+ minutes and heavy swap.
- **Workflow:** `.github/workflows/bot-image.yml` runs the bot's tests, then pushes
  `ghcr.io/thegamer1907/gopal-bot:main` and `:sha-<commit>` for amd64 and arm64.
- **Speed:** the Dockerfile cross-compiles with `$BUILDPLATFORM`/`$TARGETARCH`. The first run took about 7
  minutes.
- **Deploy and rollback:** `make prod-up` pulls the image, and `BOT_TAG=sha-…` rolls back.
- **Visibility:** the package came out public (it's linked to the public repo), so the server pulls without
  logging in.

**Bring-up, step by step:**
1. **Token:** `getMe` confirmed the prod token (@gopal_v2_assistant_bot); Harshit pasted it into the server's
   `.env` himself.
2. **Certificate:** Caddy got a Let's Encrypt certificate for `161-153-93-51.sslip.io` with http-01; 7
   validation fetches from different regions. It's valid until 1 Mar 2027 and auto-renews.
3. **Bot start:** the first start crash-looped with "permission denied" on the App key, because `secrets/` was
   700. The fix is `chmod 711 secrets` (the key file is 600 and owned by UID 10001), now in the runbook. After
   that, `getWebhookInfo` showed our URL with no errors, and Harshit's test message was answered (Caddy logged
   `POST /tg/…` from Telegram's 91.108.x.x → 200).
4. **GitHub:** the App's webhook URL now points at `/gh` with the secret. Verified by a redelivery through the
   API: 204 on both GitHub's side and Caddy's.

**The prod `.env`:**
- **Copied from the Mac:** the Anthropic and Sarvam keys, the App ID and the two Telegram user IDs, piped over SSH.
- **Generated on the server:** both webhook secrets.
- **Left out:** `GITHUB_EVENTS_URL` (smee is no longer used in prod).

**Dev bot (Mac):** it keeps the old token. Harshit chose to rely on its 2-minute GitHub check rather than add a
repo webhook. Remove `GITHUB_EVENTS_URL` from the Mac's `.env` at its next restart.

**Open:**
- the client presses Start on @gopal_v2_assistant_bot
- **no spending cap yet** (M7): set a monthly limit in the Anthropic console until then
- a restore drill, and the first `make prod-backup-pull`
- confirm the Oracle account is on PAYG (idle reclamation)
- moving to A1 later is optional

---

## 2026-12-01 (later) — M8 built: webhooks, Caddy, backups (not deployed yet)
**Decisions:**
- **Host:** Oracle Cloud Always Free, upgraded to PAYG so idle instances aren't reclaimed. Google Cloud's e2-micro
  was ruled out because its external IPv4 isn't free, and webhooks need one.
- **Hostname:** no domain, so the IP on sslip.io.
- **Bot token:** a new prod bot; the old token becomes the Mac's dev bot.
- **Webhooks:** Telegram and GitHub both use webhooks in prod, as M8 planned. smee is dev-only.

**Built:**
- **`internal/webhook`:**
  - `POST /tg/<path derived from the secret>`: checks `X-Telegram-Bot-Api-Secret-Token` in constant time; the
    update goes into the inbox through `Runner.AcceptUpdate`; a storage error answers 500 so Telegram retries.
  - `POST /gh`: checks `X-Hub-Signature-256` (HMAC), dedupes by delivery, and nudges the reconciler.
  - `GET /healthz`: pings the database.
- **Config:** `TELEGRAM_MODE` (polling | webhook), `PUBLIC_URL` (https only, Telegram's ports only),
  `TELEGRAM_WEBHOOK_SECRET` (32–256 of `A-Za-z0-9_-`), `GITHUB_WEBHOOK_SECRET` (≥20 chars) and `LISTEN_ADDR`.
- **Start-up:** `setWebhook` runs after the server listens, with pending updates kept and `allowed_updates` the
  same as polling. `NoPolling` stops `getUpdates`.
- **Prod setup:** `docker-compose.prod.yml` adds Caddy 2.10 (only the 3 routes, 10 MB body cap), a bot health
  check, log rotation, and a daily backup container (`sqlite3 .backup` plus an integrity check, 14 days). New make
  targets: `prod-up`, `prod-deploy`, `prod-status`, `prod-logs`, `prod-backup-pull`.
- **Docs:** `docs/OPERATIONS.md`.

**Tests (`go test -race ./...` green, `go vet` clean):**
- **Webhook package:** good, missing and wrong Telegram secret; the wrong path; bad JSON; a store error (500);
  GitHub good, missing, wrong-secret, non-hex, sha1, tampered-body and redelivery cases; an irrelevant event;
  routes off without secrets; health; the path derivation.
- **Config:** valid and invalid webhook settings.
- **Telegram client:** the `setWebhook` request body.
- **Runner:** `AcceptUpdate` dedupes, drops a body without an update_id, and Run never polls.

**Smoke test** (the real binary against a fake Bot API on localhost):
- `setWebhook` was sent with the derived URL, and `getUpdates` was never called.
- `/healthz` 200; Telegram 403 without the secret and 200 with it (the update reached the allowlist); GitHub 204
  signed and 401 bad.
- The Caddyfile validates (`caddy validate`), the compose override validates, and the backup command made an
  intact copy.

**Not done yet:** the server itself (Harshit is signing up for Oracle), switching the GitHub App's webhook URL,
the client starting the new bot, a restore drill on real backups, and the optional CI smoke workflow.

---

## 2026-12-01 — Bundled requests: collect changes until "build it now"
**Why:** each request costs a cold conversation, a Claude run, CI and a demo. Harshit wants one request to collect
several small changes, asking "anything else, or shall I build?" after each one is clear, until someone says build.

**Built (DESIGN §7.4):**
- **Spec:** `lifecycle.Spec` is now `{changes: [Change…]}`, at most `MaxChanges` = 5. Old one-change specs still
  parse.
- **Tools:** `Draft(…, number, change)` adds a change (0) or replaces change n. The new `RemoveChange` drops one.
  Agent tools: `draft_spec` gains a required `change_number`, and there is a new `remove_change`.
- **Read-back:** it lists every change, with ✅ build now / ➕ add more / ✏️ / ❌. ➕ is a new confirmation kind,
  `spec_more`. It goes back to draft and the bot asks what else; it's not offered once the request is full.
- **Migration 13:** rebuilds `confirmations` (the CHECK can't be altered in SQLite) and copies every row.
- **Issue:** one numbered section per change, and the title is "<first> (+N more)". Single-change issues are
  unchanged (the golden test still passes).
- **Prompt:** "one request = one change; do the first" is replaced by the collect → read back → "aur kuch?" loop.
  Unrelated wishes join the open request, and a wish during a build starts the next bundle.
- **Duplicates:** a retried turn re-adding an identical change is a no-op, and a duplicate title is refused with
  "use change_number n".

**Tests (all green, `go test -race ./...`, `go vet`):**
- **Lifecycle:** add / replace / remove / limits, the ➕ tap, the full request with no ➕, and the legacy spec.
- **Store:** migration 13 run on a migration-12 database keeps its rows and still rejects unknown kinds.
- **Runner:** an end-to-end test (read-back → ➕ → second change → ✅ → one issue with both changes), a golden test
  for the multi-change issue body, and the rows without ➕.
- **Agent:** every request tool is routed, and `draft_spec` requires `change_number`.
- **Existing test changed:** the admin ✅ label is now "✅ Build it now".

**Not done yet:**
- The live bot (Docker, up since 2026-11-30) still runs the old code. Rebuilding it applies migration 13 to the
  real bot database.
- No real-phone run yet.
- The Q&A eval wasn't re-run for the prompt change (it costs money, and it doesn't cover request flows).

**Next:** rebuild the bot (`make up`) when Harshit says so, then try a two-change request from a phone. Then M7.

---

## 2026-11-30 (late night) — M6 works end to end: request → demo → 🚀 → v0.15.2 released
**What happened (issue #4 → PR #5, red outline on an Add Order row when Rate < Final Rate):**
1. `main` (with demo scripts) was merged into PR #5 by hand; there was one docs conflict in DECISIONS.md, and both
   sides were kept.
2. CI `e2e-demo` failed: "changes the app but has no demo script". `example.mjs` passed as a regression test on GitHub.
3. The bot posted `@claude CI failed … e2e-demo`. Exactly one Claude run (37 s) added `e2e/demos/issue-4.mjs` and
   `data-testid`s on the row and the Rate box.
4. CI went green. The demo was sent at 22:12:57: "Ab" shows Rate ₹1 with the red outline, "Pehle" (main) shows the
   same customer and item at ₹7.5. Voice note sent. Harshit got a copy, with the unshown screens noted.
5. 🚀: merged as `17f43cc` (22:15:55), tagged `v0.15.2` (22:15:56), build-windows succeeded, release published
   22:18:48, request marked released 22:18:51.

**Known polish:** the "before" run stops when the script reaches a `data-testid` that only exists on the PR, so
"pehle" showed the prefilled ₹7.5 rather than ₹1 without the outline. The guide could ask for selectors that exist on
main for reaching the state, with new test ids only in the final checks.

**Next:** M7 (spending cap and `/pause` first), then M8 hosting.

---

## 2026-11-30 (night) — First real M6 run: duplicate Claude runs, useless demo; fixed
**Found (issue #4 → PR #5, red border when Rate < Final Rate):**
- 4 Claude runs again: GitHub logged and sent `ready-for-claude` twice (event ids show it; same on issue #1). The
  first run worked, the second queued behind it, and Harshit cancelled it.
- The demo showed an empty Add Order form (no steps in Claude's block), plus 3 unrelated screens picked by the
  changed-files check (pages importing `lib/markup.ts`). The block was invisible on GitHub (an HTML comment).

**Fixed:**
- **Bot:** issues are created with both labels in one call (fake GitHub now honours creation labels; the test asserts
  no second add).
- **claude.yml:** label runs use a per-issue group where the newest wins; comment runs still queue.
- **Demo scripts** (DECISIONS 2026-11-30):
  - `e2e/demos/issue-<N>.mjs` with `show(page, expect)`, plus `README.md` and `example.mjs`.
  - `plan.mjs` `planForPR` uses the script; other scripts run as regression; a bot PR without a script is a problem.
  - `demo.mjs` runs `show` before each shot, fails the "after" run on a failing script or problem, and tolerates
    "before".
  - `ci.yml` passes `BOT_PR`; `claude.yml` rule 9 asks for the script plus a visible "## Demo" line.

**Verified locally on a seeded app (fake HOME):**
- the example script passes; its Add Order screenshot shows the customer and item picked, with Final Rate and Rate
  filled from the seed
- a script expecting a missing element fails the after run (exit 1) and is tolerated on before
- planner tests: 12 pass

**Next:** merge, then update PR #5's branch, so CI fails for the missing script, the bot's auto-fix asks Claude, and
Claude adds `issue-4.mjs`. That's the real test of the loop and of a proper demo.

---

## 2026-11-30 (evening) — M6 step 3 built: reconciler, demo to the client, 🚀 ship/release, ✏️ changes
**Harshit's decisions:** webhooks now (relayed); 🚀 = merge + tag + release; a hand merge is also tagged and released.

**Did:**
- `store` migration 12: build columns on `requests` (pr, head_sha, ci_fix_attempts, stalled, admin_approved_sha,
  ship_sha, merge_sha, tag, release_url) and a `demos` table (one demo per head). `SetRequestBuild`, `AddDemo`/`HasDemo`.
- `lifecycle/build.go`: `TrackPR`, `DemoReady`, `CIFailed` (2 fixes, then stalled), `Stall`, `RequestChanges`,
  `Approve`, `ResumeShip`, `ShipFailed`, `Merged`, `Released` (starts the next queued request). `Tap` gained
  ship_ok/ship_change, bound to the head SHA.
- `github/build.go`: PRs, PR files, workflow runs by SHA, jobs, artifact download (zip via redirect), comments,
  merge-with-SHA (`ErrHeadMoved` on 409), tags, `CreateTag` (idempotent on the same commit), `ReleaseByTag`;
  `NextPatchTag`.
- `internal/demo`: `Unzip` (manifest + PNGs) and `ForClient`/`ForHarshit` (PR body markers; Roman → text,
  Devanagari → voice).
- `internal/ghevents`: smee.io SSE listener; events are only nudges, deduped by delivery id, with reconnects.
- `telegram.SendPhotos` (sendMediaGroup, or sendPhoto for one picture).
- `runner/reconcile.go` + `buildjobs.go`: the reconcile loop (2m + nudges), and the `demo.send`,
  `tg.send_photos`, `gh.comment`, `gh.ship`, `gh.release` and `noop` jobs. 🚀/✏️ taps, `/approve <n>`; `/requests`
  shows stalls and PR links.
- `agent`: `request_changes` tool and prompt lines (changes to a request being built or demoed go to Claude, not a
  new draft; 🚀 approves, words don't).
- Config: `GITHUB_EVENTS_URL` (smee channel, created and put in `bot/.env`), `GITHUB_CHECK_EVERY` (2m).

**Verified:**
- `go vet` is clean and `go test ./...` and `-race` are green. New tests cover: lifecycle M6 transitions (stale
  heads, once-per-head demos, push after demo, ship/ship_change, CI fix limit, approve, merge/release → next
  queued); demo unzip/markers; SendPhotos; the relay listener (dedupe, irrelevant events, multi-line data);
  NextPatchTag; and runner end-to-end with an in-memory GitHub. The runner cases are: PR → CI running → green →
  demo (client album/intro/buttons, admin copy) → 🚀 → merge → v0.15.2 → release → next request starts; CI red ×3 →
  2 `@claude` comments then stalled; `.github/` file blocks 🚀 until `/approve`; ✏️ → `request_changes` →
  `@claude` comment → push kills the old 🚀 → new demo; hand merge → tag + release; no PR after 2 h → one note.
- Mutation check: disabling the bot/.github guard fails `TestShipNeedsApprovalForBotFiles`.
- Before restarting: the dev DB's only request (#1) is already `released`, so no surprise release. The bot was
  restarted, migration 12 applied, and it logs "listening for GitHub events".

**Not verified yet:** anything against real GitHub and Telegram. That needs the App's webhook pointed at the smee
channel (events: pull_request, workflow_run, check_suite, release, issues, issue_comment, push), then a real
request end to end. Prompt changes are untested with the real model (paid).

**Next steps:**
1. Harshit: point the App's webhook at the smee channel and tick the events.
2. A real request: read-back → ✅ → issue → PR → CI → demo on the phone → ✏️ once → new demo → 🚀 → release.
3. Then M7 (admin commands, escalations, cost caps).

---

## 2026-12-01 (early) — M5 built: spec read-back → buttons → GitHub issue, plus claude.yml
**Harshit's decisions:** bot M5 plus a minimal `claude.yml` now (CI and demo in M6); a GitHub App for auth; photos
described in words and never uploaded (public repo); Claude Code in Actions on the subscription token.

**Did:**
- `store` migration 11: `requests`, `spec_versions`, `confirmations` (DESIGN §6), with every state through
  `released` in the CHECK. Request/spec/token queries are in `store/requests.go`. Also `UserByID`.
- `internal/lifecycle` (new): `Spec` (+`Missing`), and `Engine.Draft` (T1/T3; unchanged spec = no new version),
  `Propose` (T2; re-proposing re-issues the buttons), `AskCancel`, `Tap` (T3/T4/T19, then T5 when the slot frees)
  and `Close` (admin `/cancel`, `/done`). Every transition writes an `events` row.
- `internal/github` (new): App JWT → installation token (found via `/repos/{repo}/installation`, cached),
  `EnsureLabel`, `FindIssue` (body marker), `CreateIssue`, `AddLabels`, typed errors and `Retryable`. Raw REST.
- `telegram`: `CallbackQuery`, `Button`, `SendButtons`, `AnswerCallback`, `ClearButtons` ("not modified" = OK).
- `agent`:
  - tools `draft_spec`, `propose_spec_for_confirmation` and `cancel_request` through a `RequestTools` interface
  - `Turn.RequestsContext`, shown as a "Requests" section in the per-turn system block
  - prompt: a "Change requests" section, and notify_admin narrowed to non-request matters
  - photos go into `photo_notes`
- `runner`:
  - `requestSession` runs each tool's transition at once and queues the resulting messages with the reply
  - the read-back is appended to the reply message with ✅/✏️/❌ (English labels for the admin), and spoken in
    voice mode
  - button taps go through the inbox transaction (`handleCallback`): answer, clear the keyboard, a fixed reply,
    admin notes, and the issue job
  - `gh.create_issue` ensures both labels exist, looks up the issue by marker, creates it with `from-client`, then
    adds `ready-for-claude` separately, and tells the admin the link. Without GitHub it sends the spec to the admin.
  - admin commands `/requests`, `/cancel <n>`, `/done <n>`
  - Harshit hears when the client starts, confirms or drops a request, and when a queued request starts
- Config: `GITHUB_APP_ID`, `GITHUB_APP_PRIVATE_KEY` (path), `GITHUB_REPO`. Compose mounts `bot/secrets/` read-only
  (gitignored, as is `*.pem`).
- gopal-v2: `.github/workflows/claude.yml` (DESIGN §8.2). Verified against the action's own `action.yml` and docs:
  `allowed_bots` needs `name[bot]`, and the action doesn't open PRs by itself, so `gh pr create` is allowed and
  asked for. actionlint is clean.

**Verified:**
- `go vet` is clean and `go test -race ./...` is green. New tests:
  - lifecycle: draft versions, propose guards, ✅ → building or queued, double tap, sibling buttons, an outdated
    version, expiry, forged and stranger taps, change and cancel from the read-back, a declined cancel keeping the
    read-back, cancel/`/done` starting the queue
  - github: PKCS#1/#8 keys, JWT signature and claims, token caching, label/issue flow, error classes, a missing
    installation
  - telegram: buttons, callbacks, clear
  - runner end to end with fakes: read-back with buttons → ✅ → issue with labels and admin link; stale tap; tap in
    the agent's history and Requests context; ✏️ makes the old ✅ stale; admin request queued, `/done` starts it,
    `/requests`; an issue found by marker after a "crash" is not duplicated; GitHub off → spec to the admin;
    cancel_request → Yes; voice read-back needs Devanagari and is spoken; golden issue body
- The dev bot was rebuilt and restarted. Migration 11 applied, and it logs "GitHub issues disabled" until the App
  is set up.

**Fixed while building:** a logged button tap showed in history as "[sent a buttons, which the bot can't read]".

**Not verified:** anything on real GitHub (no App yet), the real agent following the new prompt (paid), and
claude.yml running in Actions.

**Next steps:**
1. Harshit: the GitHub App and secrets setup (DESIGN §8.1, steps 1–5).
2. Commit and push `claude.yml` to main, with Harshit's OK; issue events only run `main`'s workflows.
3. Real demo: "Sales Report me total row bold karo" → read-back → ✅ → issue → claude.yml opens a PR.
4. Then M6: webhooks, ci.yml + demo, ship.

---

## 2026-11-30 (late night) — M4 photos and documents built
**Did:**
- `internal/media`: `Classify` (before download) and `Preparer.Prepare`. Images pass through if Claude
  takes them (≤ 3.5 MB, JPEG/PNG/WebP/GIF), otherwise ffmpeg re-encodes them to JPEG ≤ 1568 px. PDFs are
  page-counted and capped at 20 pages / 15 MB. `.xlsx` becomes CSV-like text per sheet (excelize; 300 rows/sheet,
  40k chars). CSV/txt must be UTF-8 (a BOM is stripped). Unreadable files get a typed `Unsupported` reason.
- `store` migration 10: `media` table (deduped by sha256) and `messages.media_id/media_status/media_name`;
  `OutboxEnqueueAt` (delayed jobs); `SetMessageMedia`, `AddMedia`, `MediaBySHA/ByID`. `LatestAnswerableInbound`
  now counts fetched photos/documents. Messages now carry `At`.
- `telegram`: typed `Photo []PhotoSize`, `Document`, `MediaGroupID`, `BestPhoto()`; `CopyMessage`.
- `runner`: `media.fetch` job; the turn is delayed 4 s so albums or photo + "aisa chahiye" get one answer;
  `Force` for files that arrive late; `history()` attaches the newest 5 files from the last 2 h and only
  describes older ones; photos are copied to Harshit with a `notify_admin` note (`tg.copy_message`, once per
  message); fixed replies for too-big files and unreadable message types.
- `agent`: `HistMsg.Attachments` → image/document/text blocks placed before the message text; a prompt section
  on photos and files; the trace shows attachments as one line each and never clips the system prompt (it had
  grown past the 6,000-char trace clip).

**Decisions (defaults, no user input needed):**
- Attach window: 5 files / 2 h. PDF cap: 20 pages. Both keep repeat cost per turn small.
- Photos go to Harshit only when the bot forwards a note, not on every photo.
- excelize is pinned to v2.10.1: v2.11 needs Go 1.26, and the Docker build uses Go 1.25.

**Verified:**
- `go vet` is clean and `go test -race ./...` is green. New tests cover classification, PDF/xlsx/CSV/text
  preparation, store media rows and answerability, Telegram photo/document parsing and `copyMessage`,
  the attachment block layout, and runner flows. The runner flows are: photo+caption → image turn, album +
  text answered once, same photo stored once, PDF/CSV, Word file (no download), too big, unreadable PDF,
  download failing 4× → "couldn't be opened", a late photo forced through, old photos only described,
  photo copied to admin once, and media off → fixed reply.
- Image re-encoding (BMP 2000×1000 → JPEG 1568×784) was tested with real ffmpeg in the Docker Go 1.25 image.
- The dev bot was rebuilt and restarted. Migration 10 applied, and `/data/media` is writable by the container user.

**Not verified yet:** real photos/files from a phone through Claude (paid; Harshit tests live). iPhone HEIC
sent as a file: the alpine ffmpeg has an HEVC decoder, but HEIC decoding is unproven. If it fails, the agent
asks for a photo instead.

**Next steps:**
1. Harshit, from the phone:
   - a photo of a paper bill with "aisa format chahiye", which should get a short description, a question, a
     note to Harshit, and the photo copied to him
   - a screenshot of the app with a question
   - a PDF and an .xlsx
   - an album of 2–3 photos, which should get one answer
2. Still from M3: one long voice note.
3. Then M5: spec read-back → GitHub issue.

---

## 2026-11-30 (night) — M3 voice verified live on a phone
**Did:** Harshit put the Sarvam key in `bot/.env`. The first key was rejected (HTTP 403 `invalid_api_key_error`)
and was replaced; a free probe now returns 400, which means the key is accepted. The bot was recreated with voice on.

**Verified (real phone, real Sarvam + Claude):** a 3 s Hindi voice note was transcribed correctly, and the reply
arrived as a voice bubble followed by the text. Harshit rated both the transcription and the TTS voice as good.
Timings from the logs:
- STT: 1.4 s (`hi-IN`, 49 chars)
- agent turn: 3.2 s, one iteration; cold cache write, $0.12
- TTS + `sendVoice`: 4.9 s, 10 s bubble, 32 KB

That is about 10 s from the voice note arriving to the voice reply going out.

**Decisions:** keep `codemix` and `simran_enhi_customer`. The paid spike (`cmd/voicespike`) is skipped because
live use is the test. It can still be run if transcripts go wrong.

**Not verified yet:** a long note (over 25 s), which uses the silence split, with real speech (the split itself was
tested with ffmpeg in Docker). Also not yet tried: noisy audio, and the client's own voice and phone.

**Next steps:**
1. Send one 40–60 s Hinglish voice note to exercise the split path. Then the client tries it for real.
2. M4: photos and documents.

---

## 2026-11-30 (evening) — M3 voice built; spike waiting on a Sarvam key and real voice notes
**Did:**
- `internal/speech`:
  - `STT`/`TTS` interfaces, plus `Service`, which splits long notes, transcribes the pieces in parallel and joins them
    in order; splits long replies at sentence ends; and speaks them as one OGG/Opus note
  - `SplitSentences`, and `AppKeyterms` (≤ 50 app terms)
- `speech/sarvam`: STT (multipart, saaras:v4, auto-detect, codemix, keyterms) and TTS (bulbul:v4-flash, WAV,
  preprocessing). Typed `APIError`, `Retryable`, and the key never appears in errors.
- `speech/audio` (ffmpeg): `SplitForSTT` cuts at `silencedetect` pauses (`CutPoints`: latest pause in the window,
  no tiny pieces, otherwise a hard cut); `WAVsToOggOpus` uses libopus 24k, reports the duration, and enforces 1 MB.
- `telegram`: typed `Voice`; `DownloadFile` (getFile plus download, ≤ 20 MB, token redacted); `SendVoice`
  (multipart audio/ogg + duration). Audio files are no longer treated as voice notes.
- `store` migration 9: `messages.tg_file_id`, `voice_seconds`, `lang`; plus `SetTranscript`, `MessageByID`, and
  `LatestAnswerableInbound`, which replaces the text-only check: a transcribed voice note now counts as newer.
- `runner`: `voice.transcribe` and `tg.send_voice` jobs (the voice bubble goes before the text; a TTS failure still
  sends the text), the echo prefix, a `record_voice` action, and separate replies for too-long notes, unheard notes,
  STT failure (plus an admin note) and voice switched off.
- `agent`: voice-mode prompt section, `(voice)` history marker, Devanagari required for the client in voice mode
  (bounced once), and `echo_transcript` rules.
- Config: `SARVAM_API_KEY` (optional; voice is off without it), `SARVAM_STT_MODE`, `SARVAM_TTS_MODEL`,
  `SARVAM_TTS_SPEAKER`, `VOICE_MAX_SECONDS`.
- `cmd/voicespike`: transcribes received voice notes in both modes, whole and split, and renders a sample reply
  in 7 candidate voices.

**Decisions / findings:**
- Sarvam returns no transcript confidence, so the "low-confidence → confirm" step is dropped and the
  "Maine suna" echo is the safety net.
- Always request WAV from TTS and transcode ourselves (the opus container is undocumented).
- Default speaker is `simran_enhi_customer` until Harshit picks one by ear.

**Fixed while building:**
- `SplitSentences` cut a word in half ("paanc|h") when a sentence was longer than the limit. Fixed, with a test.
- With voice off, a voice note would have got the new "I understand voice notes" text. It now has its own
  voice-off message.

**Verified:**
- `go vet` clean, `go test -race ./...` green (10 packages), with new tests for Sarvam request shapes and errors,
  the speech service, cut points, the ffmpeg log parser, Telegram download/sendVoice, voice store columns, and runner
  voice flows (voice-then-text order, echo, admin English voice, silent note, STT failure, TTS failure, disabled,
  too long, text-then-voice).
- **Real ffmpeg round trip in Docker:** a 70 s note was split at pauses and rejoined to OggS, ~70 s, under 1 MB.
- The dev bot was rebuilt and restarted; it logs "voice disabled: SARVAM_API_KEY not set".

**Not verified:** real Sarvam calls and a real phone round trip (no key yet).

**Next steps:**
1. Harshit: put `SARVAM_API_KEY` in `bot/.env`, and have the client send 5–10 real voice notes to the bot: short
   questions, one or two long ones (over 30 s), one with background noise.
2. Spike, a few rupees, with Harshit's OK: `go run ./cmd/voicespike -db <copy> -out <dir>` to compare codemix and
   transcribe and test whole vs split on long notes; `-voices` to pick a speaker by ear. Record the results here
   and in DESIGN §4.
3. `make up` with the key, then a real voice round trip from both phones.

---

## 2026-11-30 (later) — M2 eval built and run; v1 prompt live; tuning paused
**Did:**
- Built the Q&A eval. Full write-up, results and how to resume are in **`bot/docs/EVAL.md`**.
  - 29 cases written from the docs (`bot/eval/qa/cases.json`; Harshit reviewed them).
  - Runner `bot/cmd/eval`. It calls the real `agent.Respond`, with docs pinned to `84e1551`.
  - Grading: code checks plus an Opus 5.5 judge. Harshit approved it at the pilot.
  - Results go to `.claude/hillclimb/bot-qa/`.
- Agent changes:
  - `Result` now carries `Trace`, `ToolCalls`, `Rewrites` and `StopReason`.
  - `agent.UsageFromMessage` and `agent.RunReadTool` are exported for the eval.
- Grader fixes found by the pilot:
  - the judge gets the docs digest, and re-runs the bot's searches and reads to see exactly what it saw
  - one case first to warm the cache, then the rest in parallel
  - `-regrade` and `-selftest` modes
- Harshit's behaviour decisions: forward requests right away even when ambiguous, forward follow-ups, never
  promise. They're encoded in the cases and in **v1**.
- **v1** is the live bot:
  - prompt: those three rules
  - code: the word limit also bounces plain-text replies

**Results** (58 answers each): baseline 96.6% (56/58) → v1 91.4% (53/58). That's within noise (±7–10 points).
- v1 fixed the unauthorised promise and the 105-word admin reply.
- v1 regressed by forwarding "GST return bhi file kar doge?" (2/46 false alarms).
- The other v1 failures look like variance: doc-internal names leaked, a wrong "last month" date, an
  unneeded sort instruction.
- About $3.50 spent in total, including about $0.42 I wasted on parallel cache writes (now fixed).

**Decision (Harshit):** stop tuning for now and resume with real client messages. v1 stays live, and the
untested v2 ideas are queued in EVAL.md.

**Verified:**
- `go vet` clean, `go test -race ./...` green, including new tests for the trace and counters, plain-text
  bounce, code checks, evidence rebuilt from a clipped trace, and the case file.
- Grader self-test passes 6/6 (oracle, true extra detail, invented detail, empty, "Pata nahi.", wrong question).
- The dev bot was rebuilt and restarted on v1.

**Next steps:**
1. Real usage: Harshit and the client use the bot. Collect bad or odd replies; they become eval cases
   (EVAL.md → "Adding real cases").
2. Then v2 from the queued ideas: "can the app do X?" questions aren't forwarded; plain words instead of
   doc-internal names; a Devanagari bounce. Measure it with `make eval VARIANT=v2`.
3. M3: voice (Sarvam), starting with the spike on real voice notes.

Nothing is committed. If the eval is committed later, the intended set is `bot/cmd/eval`, `bot/eval/qa`, and
`.claude/hillclimb/bot-qa/` minus what `.gitignore` excludes (traces, `.docs`, `report.html`, backups).

---

## 2026-11-30 — Shorter replies, real `notify_admin`, `/start` greeting
**Why:** Harshit's real-phone test found the answers too verbose. His admin replies were 120–175 words, with bullet lists,
`**bold**` that Telegram showed literally, and "Source: … I haven't opened the code" footers. A real run also showed the
bot telling the client "Maine Harshit ko bata diya hai" while M2 had no way to notify anyone.

**Did:**
- Prompt v2 (`internal/agent/prompt.go`):
  - a "Length" section: answer only what was asked; no preamble, closing offers, Source lines or caveats; no extra
    detail (column positions, badges, formulas); plain text only
  - targets: client 1–2 sentences, ≤40 words; admin 1–3 sentences, ≤60 words
  - one good example reply per role, plus a second client example
  - the client is no longer called "Papa" (just "aap"/"ji")
- **Hard length limit in code:** a `reply` over 60 words (client) or 70 words (admin) goes back to the model once with
  "too long, rewrite in ≤ N words". A second over-long reply is accepted rather than looping.
- `agent.PlainText` runs on every reply (admin too): it strips `**`/`__`, `#` headings, and turns `-`/`*` bullets into `•`.
- **`notify_admin` tool**, the first tool from DESIGN §5.3:
  - the client's change requests and bug reports become an English note with his words quoted
  - it reaches Harshit as "📝 From the client: …", queued in the same transaction as the reply
  - at most 2 per turn, duplicates removed, refused in the admin's own chat
  - the prompt allows "I've told Harshit" only after the tool has been called
- `/start` gets a fixed greeting per role, with no model call.
- `cmd/ask` prints admin notes.

**Verified:**
- `go vet` clean, `go test -race ./...` green. New tests cover the bounce (once, then accept), the role limits,
  `notify_admin` (dedupe, refused for admin), note delivery to the admin chat, `/start`, and `PlainText`.
- **Real API** (Sonnet 5.5, real docs) via `make ask`, 4 rounds while tuning. Final round:
  - client answers 30–45 words in natural Roman Hindi; "GST kitna bana?" correctly says the bot can't see data and
    points to Reports → Purchase Summary
  - the phone-number request produced a real admin note with his quote and an open question about which screen
  - admin answers 55–60 words; the markup question was bounced once and came back at 55 words
- Cache works as designed: about $0.12 for the first call after a prompt change (the 1h cache write), then about
  $0.005 per question. Total spent on tuning was about $0.56.
- The dev bot was rebuilt and restarted with `docker compose up -d --build`. It loaded docs from disk and is running
  on `claude-sonnet-5-5`.

**Next steps:**
1. Harshit and the client keep using it from their phones. Send me any reply that's still too long, too short, or wrong.
2. The M2 eval (~20 real questions) is still pending Harshit's OK. It costs about $0.25 now, with the cache.
3. Then M3: voice.

---

## 2026-11-29 (evening) — Model switched to Sonnet 5.5, 1-hour prompt cache
**Why:** API usage is billed separately from Harshit's Claude subscription. On Opus with a 5-minute cache, most of
Dad's spread-out messages would have paid to write the ~20k-token fixed prompt block each time (about $0.10–0.15 a question).
**Did:**
- Default model is now `claude-sonnet-5-5` (`config.DefaultModel`). Override with `ANTHROPIC_MODEL`.
- The tools + prompt + digest breakpoint now uses `ttl: "1h"`. The automatic per-turn breakpoint stays 5 minutes,
  placed after it as the API requires.
- Cost accounting prices 1h cache writes at 2× input and 5m writes at 1.25×, using `usage.cache_creation`.
  The Sonnet 5.5 price row was added.
- Updated: DESIGN D3, PLAN, `.env.example`, and the root DECISIONS entry.

**Verified:** `go vet` clean, `go test -race ./...` green. The request-shape test asserts `"ttl":"1h"` and the Sonnet
model, and a new test checks the cost formula for a mix of 1h and 5m writes. Not yet run against the real API (no key).

**Next steps:** unchanged. Add the key, `make up`, and try questions on the phone. Watch `docker compose logs` for
`cache_write` on the first question and `cache_read` on the follow-ups.

---

## 2026-11-29 (later) — M1 verified on a phone; M2 (agent Q&A) built
**M1:** Harshit ran it with a real dev bot and confirmed the echo works on Telegram.

**Did (M2):**
- `internal/appdocs`: downloads the public gopal-v2 tarball (no git), keeps docs/frontend/Go files
  (not `bot/`, bindings or tests), swaps it in atomically, and keeps the old copy if a refresh fails.
  - Search: case-insensitive, ranked by how many query words a line matches, `docs/` first, with the
    markdown section heading.
  - Read: sandboxed to indexed files, at most 400 lines.
  - Digest: FEATURES.md + UI.md, about 70 KB.
- `internal/agent`: a manual tool loop on `anthropic-sdk-go/v2` v2.15.0 using the beta Messages API.
  - Request settings: Opus 5.5, adaptive thinking, effort `low`, server-side fallbacks `"default"`.
  - Caching: an explicit breakpoint after tools + system prompt + digest, plus automatic caching for
    later iterations.
  - Tools: `search_app_docs`, `read_repo_file`, and `reply` (strict, all fields required). Calling
    `reply` ends the turn.
  - If the model answers in plain text without `reply`, the text is accepted.
  - Refusal, the iteration cap (8) and unusable output are typed errors.
  - Client replies go through `ForClient`, which strips code and paths.
  - `Summarize` maintains the rolling summary.
  - System prompt v1 is in `prompt.go`: Roman Hindi to Papa, English to Harshit, docs-first, no jargon.
- `internal/runner`: text messages now go to an `agent.respond` outbox job instead of the echo.
  - A newer text message supersedes an older job; a newer voice note does not.
  - Typing heartbeat every 4 s.
  - History window of 20–40 messages, with the rolling summary for older ones.
  - Usage is logged to `llm_usage` and to the logs, with an estimated cost.
  - Retries: 3 at most, transient errors only. On giving up, the user gets an apology and admin gets a note.
  - Voice, photo and documents get a fixed "text only for now" reply.
- `internal/store`: migrations 7 (`llm_usage`) and 8 (`summaries`); `AddMessage` now returns its id.
- `internal/telegram`: `sendChatAction`, and `SplitText` (rune-safe, splits replies over 4096 chars).
- `internal/config`: `ANTHROPIC_API_KEY` (required), `ANTHROPIC_MODEL`, `AGENT_MAX_ITERATIONS`,
  `APPDOCS_REFRESH`, `APPDOCS_TARBALL_URL`.
- `cmd/ask`: dev tool. `-search` needs no key; with a key it runs one real turn and prints its cost.
  `make ask Q=...` runs it.

**Fixed while testing:**
1. On first boot the bot answered before the docs finished downloading. It now waits for the first
   download when there's no copy on disk.
2. A text job could be marked superseded by a newer *voice* message and then never answered. Now only
   newer text supersedes. There's a test for this.

**Verified:**
- `go vet` clean and `go test -race ./...` passes in all 6 packages.
  - New agent tests: the tool loop, the request shape, the cached prefix staying byte-identical
    across turns and users, the plain-text fallback, sanitizing, bouncing an empty reply back to the
    model, the iteration cap, refusal, docs unavailable, and the read sandbox.
  - New runner tests: one answer for a burst of messages, history across turns, voice gets the
    fixed reply, text followed by voice, permanent failure (apology + admin note), transient failure
    then recovery, giving up after 3, summary folding and reuse, and retryable error classification.
- Live search against the real gopal-v2 tarball: 92 files, sensible hits.
- Docker image rebuilt. Container end-to-end test against a fake Telegram plus a fake Claude
  (`ANTHROPIC_BASE_URL`): docs loaded before the first message, the digest is in the cached system
  block, a real search result reached the model, typing was shown, the reply was sent with the path
  stripped, and no secrets appeared in the logs.

**Not verified:** real Claude output quality (no API key on this machine) and a real phone conversation.

**Next steps:**
1. Harshit: add `ANTHROPIC_API_KEY` to `bot/.env`, then `make up` (rebuilds the image). The running M1
   container won't start under the new code without a key.
2. Try a few questions as Papa and as admin. `make ask Q="..."` also works without Telegram.
3. Build the M2 eval: about 20 real "how do I…" questions with expected answers. It costs money, so
   only with Harshit's OK.
4. Then M3: voice in and out (Sarvam), starting with the spike on real voice notes.

---

## 2026-11-29 — M1 skeleton built
**Did:**
- `bot/go.mod` (module `github.com/thegamer1907/gopal-v2/bot`, go 1.25, only dependency `modernc.org/sqlite`).
- `internal/config`: env config. Fails fast and lists every problem at once; client and admin must be different users.
- `internal/store`: SQLite with an append-only migrations slice (same policy as gopal-v2). Tables `users`, `inbox`,
  `outbox`, `messages`, `events`, `settings`. Timestamps are Unix ms. There's a `Tx` helper, so a handler and its
  "done" mark commit together.
- `internal/telegram`: minimal raw-HTTP Bot API client (`getUpdates`, `sendMessage`, `deleteWebhook`).
  - Errors never contain the bot token (Go's `*url.Error` embeds the full URL, so it's redacted).
  - `Retryable`: network errors, 429 and 5xx are retried. 400 and 403 (e.g. the bot was blocked) are permanent.
  - Honours `retry_after`.
- `internal/runner`:
  - Poller: stores each update in the inbox, then advances the offset (kept in `settings`).
  - Worker: one transaction per inbox item, items handled in order. A failing item is retried, then parked after 5 tries.
  - Executor: idempotent outbox, backoff 1s → 2s → … capped at 10 min, +20% jitter. Max 8 attempts, then `dead`.
  - Allowlist from config. Unknown senders and group chats are written to `events` with no reply. Echo is `client: …` / `admin: …`.
- `cmd/gopal-bot`: calls `deleteWebhook` on start, uses JSON slog, shuts down gracefully on SIGTERM.
- `Dockerfile` (static binary + ffmpeg, non-root, `/data` volume), `docker-compose.yml`, `.env.example`, `Makefile`,
  `.gitignore`, `.dockerignore`.

**Verified:**
- `go vet` is clean. `go test -race ./...` passes in all 4 packages. The tests cover:
  - allowlist and roles, including the ignored stranger and the ignored group chat
  - a re-delivered update handled only once
  - a restart after polling but before processing, and a restart after processing but before sending, each sending exactly once
  - retry with backoff, `retry_after`, a permanent error going dead, max attempts going dead
  - migrations re-run on an existing file without data loss, inbox dedupe and poison-item parking, outbox idempotency, transaction rollback
- The Docker image builds (187 MB).
- Container smoke test against a fake Telegram API on the host:
  - client and admin each got exactly one echo; the stranger was ignored and logged
  - the deliberately re-delivered update wasn't echoed twice
  - `docker restart`: clean shutdown, state kept on the volume, only the new message echoed after restart
  - the token never appeared in logs

**Not verified:** a real phone and real Telegram. That needs a dev bot token and the two user IDs in `bot/.env`.

**Next steps:**
1. Harshit: create `@<something>_dev_bot` with @BotFather, put the token and the two numeric user IDs in `bot/.env`,
   run `make up` (or `make run`), and message the bot from both phones plus a third account.
2. M2: agent Q&A in Roman Hindi (gopal-v2 docs clone, search/read tools, Opus 5.5 tool loop, `reply` tool).
