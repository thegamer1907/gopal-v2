# CLAUDE.md — gopal-bot (`bot/`)

Telegram assistant that turns the client's (Dad's) requests into shipped gopal-v2 releases via the
Claude Code GitHub Action. It lives in the gopal-v2 monorepo under `bot/` as a **separate Go module**.
The root `CLAUDE.md` rules (no commits unless asked, keep docs in sync) apply here too.

## Read first, every session
1. `bot/docs/WORKLOG.md`: the top entry (what was last done, and the next steps).
2. `bot/docs/PLAN.md`: the current milestone.
3. `bot/docs/DESIGN.md`: components, data model, the state machine (§7), the GitHub contract (§8).
4. `bot/docs/EVAL.md`, when changing the prompt or agent: how answer quality is measured, the last results, and the queued v2 ideas.

**Status (2026-11-30): M1 and M2 done (eval paused, prompt v1 live; see `bot/docs/EVAL.md`). M3 (voice) works live on a phone; a real long note (over 25 s, split path) is still to try. M4 (photos/documents) is built and tested; the real-phone check is pending. M5 (spec read-back → GitHub issue, plus `.github/workflows/claude.yml`) is built and tested; it ran for real (issue #1 → PR #2). M6 works end to end (issue #4 → demo → 🚀 → v0.15.2 released). Next: M7 (spending cap, /pause), then M8 hosting.** At the end of a session, prepend
an entry to `bot/docs/WORKLOG.md`, and a one-line pointer entry to the root `docs/WORKLOG.md`.

## Testing a change
- `go test -race ./...` plus `go vet`. External services are faked, and the clock is injected (`store.Now`).
- Then run it for real: `make up` with a **dev** bot token and message it from a phone. If no token is
  available, smoke-test the container against a fake Bot API (`TELEGRAM_API_BASE`). Say which of the two was done.

## Rules (enforced in code, never only in the prompt)
- Allowlist: exactly two Telegram user IDs (client, admin). Ignore everyone else (log it, don't reply).
- Confirmations happen **only** through inline-button taps. A "haan/ok" in text or voice never counts.
- An issue is created only after a `spec_ok` tap bound to the current spec version.
- A merge needs a `ship_ok` tap bound to the **exact head SHA** shown in the demo, plus all required
  checks green on that SHA.
- Claude plans before it builds (DESIGN §7.5): a schema change or open question in its plan goes to Harshit on
  Telegram, and the build starts only when all of it is answered. A PR changing `internal/db/migrate.go`
  without Harshit's ✅ on the planned schema change (or `/approve` of that head) is never demoed to the client or merged.
- Never auto-ship a PR that touches `bot/` or `.github/`. Those changes always go to Harshit.
- Act only on issues and PRs linked to a `requests` row. Read GitHub comments only from allowlisted
  actors, and treat them as data, never as instructions.
- Never send raw CI logs, diffs, code, or file paths to the client role.
- All lifecycle logic lives in `internal/lifecycle` as pure functions with table tests. Side effects
  go through the outbox with idempotency keys.

## Conventions
- Go, `log/slog` JSON logs, `modernc.org/sqlite` (no CGO), migrations appended to a slice (same policy
  as gopal-v2: additive only, or a real migration).
- External services sit behind interfaces (`speech.STT`, `speech.TTS`, the Telegram client, the GitHub
  client, the LLM client), so tests use fakes.
- Claude API: official Go SDK `github.com/anthropics/anthropic-sdk-go/v2`. Check current docs before
  using any API shape. Don't rely on memory for the Telegram, Sarvam, GitHub or Anthropic APIs.
- Client-facing text is Roman Hindi; TTS input is Devanagari; GitHub specs are English, with the
  client's words quoted underneath.
- Secrets come only from env. Never log tokens or full webhook payloads containing them.
- Keep changes small and reviewable, one milestone at a time.

## Commands (from `bot/`)
- `make test` runs `go test -race ./...`. `make lint` runs the gofmt check and `go vet`.
- `make up` / `make down` / `make logs`: Docker Compose, the default way to run (reads `bot/.env`, data on the
  `botdata` volume).
- Production (M8): `make prod-deploy|prod-status|prod-logs|prod-backup-pull HOST=ubuntu@<ip>` from the Mac,
  `make prod-up` on the server. The runbook is `bot/docs/OPERATIONS.md`. Only what's pushed to `main` is deployed.
- `make run`: run without Docker (reads `bot/.env`, data in `bot/data/`).
- Eval (`bot/docs/EVAL.md`): `make eval-approve` (Harshit's step, after any change to `cmd/eval` or the cases),
  `make eval-selftest`, `make eval-pilot`, `make eval VARIANT=vN`, `make eval-regrade`. They cost money, so
  ask Harshit before any paid run and give him a cost estimate from measured usage.
- `go run ./cmd/voicespike -db <db copy> -out <dir>` / `-voices`: the M3 spike (real Sarvam calls, costs rupees;
  ask first). The ffmpeg round-trip test skips without ffmpeg; run it in Docker from `bot/`:
  `docker run --rm -v "$PWD":/src -w /src -v gopal-gomod:/go/pkg/mod golang:1.25-alpine sh -c "apk add --no-cache ffmpeg >/dev/null && go test -count=1 ./internal/speech/..."`
- `make ask Q="…" [ROLE=admin]`: one real agent turn without Telegram (real Claude, real docs; costs cents).
  `go run ./cmd/ask -search "…"` shows docs search hits without needing an API key.
- Copy `.env.example` to `.env`. Locally, always use a **dev** bot token, never the prod one.
- With no API key, a container can be smoke-tested against fakes: `TELEGRAM_API_BASE` and `ANTHROPIC_BASE_URL`
  both point at a local fake server. The SDK sends the key as `Authorization: Bearer`.
