# gopal-bot — Plan (DRAFT — awaiting approval)

Each milestone ends with a **demo you can do on your phone** and tests that run in `go test ./...`
(from `bot/`). Nothing is committed until you say so. Milestones assume D0–D4 in `DESIGN.md §12` are
answered on 2026-11-29: Go, monorepo `bot/`, 1 active + queue, **one model for every LLM call** (Opus 5.5 at first; switched to **Sonnet 5.5** for cost on 2026-11-29),
hosting decided later. The bot is **dockerized from M1** so moving to a host is lift-and-shift.

Testing conventions throughout: fakes for Telegram / GitHub / Sarvam / Claude behind interfaces;
`internal/lifecycle` is pure and table-tested; an in-memory SQLite per test; golden files for
rendered messages (Roman Hindi text, issue bodies).

---

## M1 — Skeleton ✅ done 2026-11-29 (Harshit verified it on a real phone)
**Build:** `bot/go.mod`, `cmd/gopal-bot`, config from env (fail fast on missing), slog JSON logs,
SQLite + migrations runner (same pattern as gopal-v2's `internal/db/migrate.go`), tables `users`,
`inbox`, `outbox`, `messages`, `events`, `settings`. Telegram long-polling via the inbox; allowlist
+ roles; text echo ("client: …" / "admin: …"); unknown senders logged, no reply. Makefile/`justfile`
targets `run`, `test`, `lint`. **Dockerfile (multi-stage: static Go binary + ffmpeg) + `docker-compose.yml`**
with a named volume for `data/` and an `.env` file. `docker compose up` is the default way to run it locally.
**Demo:** Dad's and your accounts get an echo; a third account gets nothing and shows in the log.
Kill the process mid-flight and restart → no lost or duplicated echo.
**Tests:** allowlist/roles; inbox dedupe by `update_id`; outbox idempotency + retry/backoff schedule;
migration runner idempotent on an existing DB.

## M2 — Agent Q&A in Roman Hindi ✅ done 2026-11-30 (tested on phones; eval baseline 96.6%, v1 live; see EVAL.md)
**Build:** `internal/appdocs` (clone gopal-v2 into `data/gopal-v2`, pull on start; `search_app_docs`,
`read_repo_file` with path sandboxing); `internal/agent` manual tool loop on the Go SDK, system prompt
v1, cached app digest (FEATURES.md + UI.md), `reply` tool with Roman + Devanagari, iteration cap,
`llm_usage` logging, rolling summary (same model, effort `low`), refusal handling + fallbacks.
**Demo:** Dad asks "Purchase bill me Final Rate kaise dekhte hain?" and gets a correct, short Roman-Hindi
answer citing the right screen; you ask in English and get English with file pointers.
**Tests:** tool loop with a scripted fake Claude (tool_use → tool_result → reply); iteration cap;
path traversal rejected in `read_repo_file`; client-bound output filter strips paths/code; usage rows
written; prompt-cache breakpoint placement stable (byte-identical prefix across turns).
**Eval:** built 2026-11-30, with 29 cases, code checks and an Opus judge. See `bot/docs/EVAL.md`. Tuning is paused
until there are real client messages to add as cases.

## M3 — Voice in, voice out ✅ live on a phone 2026-11-30 (short notes; a real long note over 25 s not yet tried; spike skipped; see WORKLOG)
**Build:** `speech.STT`/`speech.TTS` interfaces; Sarvam STT (`saaras:v4`, auto-detect, codemix,
keyterms); ffmpeg silence-split for >25 s; Sarvam TTS (`bulbul:v4-flash`, chosen speaker) →
ffmpeg → OGG/Opus mono 24 kbps; chunking at 2,500 chars and 1 MB; `sendVoice`; chat-action
heartbeats; "Maine suna: …" echo; low-confidence confirm.
**Spike first (½ day):** 10 real voice notes from Dad → compare `codemix` vs `transcribe`; check the
REST duration limit; check whether `opus` output is Ogg-wrapped; pick a speaker.
**Demo:** Dad sends a 60-second Hinglish voice note → gets "Maine suna…" + a voice bubble + text reply.
**Tests:** chunking/concat (with a fake ffmpeg runner + one real-ffmpeg integration test behind a
build tag); voice-in ⇒ voice+text out, text-in ⇒ text out; TTS failure degrades to text.

## M4 — Photos and documents 🔨 built 2026-11-30 (real-phone check pending; see WORKLOG and DESIGN §4a)
**Build:** `media` table, download ≤20 MB, dedupe by sha256; photos as image blocks for the current
turn; PDFs as document blocks; Excel → CSV text via a small parser (`excelize`) for the agent;
attach media ids to drafts.
**Demo:** Dad sends a photo of a paper bill + "aisa format chahiye" → the agent describes what it sees
and asks a sensible clarifying question.
**Tests:** media dedupe; oversized file → polite refusal; image only re-sent while relevant
(token budget); Excel→CSV conversion.

## M5 — Spec read-back → GitHub issue 🔨 built 2026-11-30 (needs the GitHub App + secrets, and claude.yml on main, before the real demo; see WORKLOG and DESIGN §8.1)
**Build:** `requests`, `spec_versions`, `confirmations` tables; `internal/lifecycle` T1–T5, T19 (cancel
for pre-issue states); `draft_spec` / `propose_spec_for_confirmation` / `cancel_request` tools; buttons
with opaque tokens; GitHub App auth + `CreateIssue` + labels; issue template (§8.4); attachment upload
per the **spike** in DESIGN §8.3; queue (D2).
**Prereq on gopal-v2 side:** GitHub App created & installed; `claude.yml` has `allowed_bots`; the PR is
created with a non-`GITHUB_TOKEN` token (DESIGN §8.2). I'll list exact diffs; you apply/approve.
**Demo:** a real tiny request ("Sales Report me total row bold karo") → read-back voice + buttons → tap ✅
→ issue appears with label → `claude.yml` starts.
**Tests:** full transition table for these states incl. stale token / wrong version / double tap /
non-allowlisted tapper; issue creation idempotent across a crash (body marker look-up); golden issue body.

## M6 — Build → demo → changes → ship → release ✅ end to end 2026-11-30 (issue #4 → v0.15.2)
**Order (agreed 2026-11-30):**
1. ✅ Seed data: `internal/seed`, `internal/dbtest`, `cmd/seed` in gopal-v2. Also `claude.yml` now writes the client
   summary in Roman Hindi + Devanagari (no API call to rewrite it).
2. ✅ (2026-11-30, PR #3) `ci.yml`: `checks` (vet/test/Vitest/build), upgrade check (a Go test inside `checks`: SQL dumps of the seed from each release → migrate
   → rows intact), `bot`, `e2e-demo` (xvfb + `wails dev` on a seeded DB via a temp config dir → Playwright screenshots;
   wait for the backend before loading pages).
3. ✅ (2026-11-30; real run: issue #4 → v0.15.2) Bot: webhooks + reconciler, the demo predicate, screenshots + 🚀/✏️, `@claude` changes, ship (merge on 🚀, tag,
   release). Plus a new transition for a PR merged by hand on GitHub, which retires `/done`. Also set
   `restrict_untrusted_prs: false` for our own App's PRs (DESIGN §8.2).

**Build:** `/gh` webhook receiver (HMAC, delivery dedupe); reconciler poll; T6–T18, T20–T21; demo
predicate (§8.5); artifact download/unzip; media groups + MP4 (re-encode if >50 MB); "For the client"
extraction (markers; already Roman Hindi + Devanagari, written by Claude in claude.yml, so no model call) → voice; `request_changes` → `@claude`;
CI-fix auto-comment ×2; ship guards; merge with SHA; next-patch tag; `release.published` → link.
Dev loop via `gh webhook forward` to localhost.
**Demo:** end-to-end on a throwaway request: demo arrives on the phone, Dad asks a change by voice, new
demo arrives, Dad taps ship, release link arrives, app's "Check for updates" sees it.
**Tests:** **recorded happy-path replay** (fixtures of real webhook payloads + Telegram updates, fake
clock) asserting the exact outbound sequence; out-of-order events; webhook for an old SHA ignored;
`needs-human-review` blocks then `/approve` unblocks only for the same SHA; merge 409 → back to building;
PR touching `bot/` never auto-ships; next-tag calculation (`v1.2.9`→`v1.2.10`, ignores `bot-v*`, non-semver).

## M7 — Admin commands, escalations, cost caps
**Build:** `/status`, `/pause`, `/resume`, `/approve`, `/retry`, `/cancel`, `/tag`, `/queue`, `/usage`,
`/rollback` (if D5-8 approved); admin digest of new specs/ships; daily token budget + per-message
iteration cap enforced; reminders (T20) and stall timers (T21).
**Demo:** `/pause` stops all GitHub writes while chat still works; exceeding a tiny test budget triggers
the polite client message + admin alert.
**Tests:** every admin command role-gated; pause blocks outbox GitHub effects but not Telegram;
budget math; timers fire once (dedupe key).

## M8 — Deploy ✅ live 2026-12-01 (Oracle Always Free Ampere A1, https://129-146-163-174.sslip.io, @gopal_v2_assistant_bot; see OPERATIONS.md)
**Done:** the webhook server (`internal/webhook`, `/tg/<derived path>`, `/gh`, `/healthz`), `TELEGRAM_MODE` and
`setWebhook` on start, the prod compose override (Caddy, health check, daily backup), the make targets and
`docs/OPERATIONS.md`. Tests: signatures good/bad/missing, config validation, `setWebhook`, and the webhook path into
the inbox. Smoke-tested locally against a fake Bot API. **Live (2026-12-01):** the image is built by CI and pulled from GHCR, Caddy has a Let's Encrypt certificate, the
Telegram webhook works (the admin's test message was answered), and the GitHub App webhook is verified by a
redelivery (204). **Left:** the client presses Start on the new bot, a restore drill, the first off-box backup
pull, and M7's spending cap.
**Build:** add Caddy to the existing `docker-compose.yml` (a prod override file), Caddyfile with the two
routes, `setWebhook` on start (prod token), health check, daily SQLite backup + restore drill,
`docs/OPERATIONS.md` runbook (rotate secrets, restore backup, re-point webhooks, read logs, common
stalls and how to unstick them).
**Demo:** bot running on the VPS; Dad uses it for a real request; you restore yesterday's backup into a
scratch container and it boots.
**Tests:** webhook signature verification (Telegram secret header, GitHub HMAC) with good/bad/missing
signatures; config validation; container smoke test in CI (optional workflow, path-filtered to `bot/**`).

---

## Out of scope for v1
Live calls (Mini App + WebRTC), WhatsApp, more than two users, the bot editing code itself, touching
Dad's real database.
