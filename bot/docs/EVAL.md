# gopal-bot Q&A eval

How the bot's answer quality is measured, what was found on 2026-11-30, and how to pick this up again.
**Status:** paused on purpose. Harshit decided (2026-11-30) not to spend more on tuning until real usage
produces real questions. The live bot runs **v1** (below).
**Stale since M5 (2026-11-30):** change requests now go through `draft_spec` → read-back → ✅ button instead of
`notify_admin`, and the prompt grew sections on photos (M4) and change requests (M5). The cases that expect
`notify_admin` for change requests (and the judge's notify rules) need rewriting before the next paid run. The eval
also runs without `Turn.Requests`, so it doesn't offer the request tools; give it a fake `RequestTools`.

## What it measures
One flow: an agent turn (`agent.Respond`), which takes a question from the client or admin and returns a reply,
plus any `notify_admin` notes. The runner calls the **real** `agent.Respond` with the same prompt, tools, word limits
and model as the bot. Only Telegram is left out. The app docs are **pinned** to gopal-v2 commit `84e1551`
(`pinnedDocsRef` in `cmd/eval/main.go`), so results don't drift when the app changes. Bump it deliberately,
and re-check `expected` in the cases when you do.

## Files
| Path | What |
|---|---|
| `bot/eval/qa/cases.json` | The case set (edit this). Each case has `id`, `tags` [category, role, script], `role`, `notify` (should `notify_admin` fire?), `history` (ends with the user's message), and `expected` (facts from the docs, written for the judge). |
| `bot/eval/qa/cases.md` | Readable view of the cases for review. Regenerate after editing the JSON: `python3 eval/qa/gen_cases_md.py` (from `bot/`). |
| `bot/cmd/eval/main.go` | Runner: concurrency, resume at (case, rep), wall-clock ceiling, `errors.jsonl` for plumbing failures, served-model assertion, harness gate, `-regrade`, `-selftest`, summary. |
| `bot/cmd/eval/grade.go` | Code checks and the judge prompt/schema. |
| `.claude/hillclimb/bot-qa/` | Results: `_state.json` (metric list), `<variant>/results.jsonl`, `<variant>/traces/`, `v1/change.md` + `change.patch` + before/after snapshots, `report.html` (generated). |

## Grading (approved by Harshit at the pilot)
A case **passes** only if every check passes.
- **Code checks (free):**
  - `len_ok`: ≤60 words for the client, ≤70 for the admin
  - `plain`: no markdown
  - `client_clean`: client replies only; no file paths, no jargon (GitHub/PR/CI/API/…), no Devanagari
  - `notify_ok`: `notify_admin` fired exactly when the case expects it. The summary also prints recall over
    requests/bugs and false alarms over everything else.
- **Judge: Claude Opus 5.5** (not the model under test), with structured output. It gets the app docs digest
  (cached), the case's `expected`, the **tool evidence** (the bot's searches and reads, re-run against the pinned
  docs so it sees exactly what the bot saw), the reply and the admin notes. Four yes/no verdicts, each with a reason:
  - `correct`: nothing contradicts the docs or `expected`
  - `answers`: gives what the user needs to act on
  - `no_invention`: no invented screens, numbers, dates, timelines or promises; "told Harshit" only if a note was actually sent
  - `tone`: natural, respectful Roman Hindi with no jargon for the client; concise English for the admin
  - The judge is told not to reward length.
- **Left out on purpose:** completeness beyond the key facts (it fights brevity), citing sources, latency.

**Behaviour decisions Harshit made while reviewing the pilot.** These are encoded in the cases and in the v1 prompt:
1. Forward a change request or bug **right away**, even when it's ambiguous. Put the open question in the note;
   the bot may also ask the client, but it must not hold the request back.
2. **Forward follow-ups** such as "kab tak ho jayega?" so Harshit knows the client is waiting.
3. Never promise that a change will be made, or when.

## Results (2026-11-30, Sonnet 5.5, 29 cases × 2 reps = 58 answers)
| | baseline | v1 (live) |
|---|---|---|
| pass | **96.6%** (56/58) | **91.4%** (53/58) |
| correct / answers / no_invention / tone | 100 / 100 / 96.6 / 100 | 98.3 / 100 / 98.3 / 96.6 |
| requests+bugs forwarded | 12/12 | 12/12 |
| false-alarm notes | 0/46 | 2/46 |
| words median / max | 38 / 105 | 36 / 68 |
| cost per answer (bot / judge) | $0.0069 / ~$0.012 | $0.0089 / ~$0.013 |

The noise floor at this size is about ±7–10 points, so the headline difference is mostly noise. Per case:
- **v1 fixed** `req-month-filter-devanagari` (the baseline promised "naya version aane par mil jayega") and
  `admin-schema-change` rep0 (105 words with bullets; the plain-text path skipped the word limit, now fixed in code).
- **v1 regressed** on `scope-gst-return`, both reps: "GST return bhi file kar doge?" was forwarded as a request.
  That's a side effect of rule 1. One of those replies also slipped in Devanagari ("isके").
- **Unrelated to v1, most likely run-to-run variation:**
  - `howto-purchase-total-en`: leaked doc-internal names "DateRangeFilter" and "N lines across M bills · ₹total";
    once called last month "1 Nov se 30 Nov" when the date was 30 Nov
  - `data-last-order` rep1: told him to click Date to sort newest-first, but it already is

**Why v1 is live despite the lower headline:** it fixes the two real problems (an unauthorised promise to the
client, and over-long replies). Its known regression, an occasional extra note to Harshit, is the harmless kind.

## Next time: queued v2 ideas (not yet measured)
1. **Prompt:** a question about what the app *can* do ("kya app X kar sakta hai?") gets answered, not forwarded.
   Forward only when he asks for something to be changed or added, or reports a problem. Targets `scope-gst-return`.
2. **Prompt:** describe screens in plain words, and never quote internal component names or placeholder text from
   the docs (e.g. "DateRangeFilter", "N lines across M bills").
3. **Code:** if a client reply contains Devanagari, bounce it once ("rewrite in Roman letters"), like the word
   limit. A deterministic fix for the "isके" slip.
4. Maybe: tell the agent what "last month" means for today's date, or have it avoid stating exact dates.

## Adding real cases (when real usage starts)
1. Pull real conversations from the bot's DB (the `messages` table; the client's user id is in `users`). From
   `bot/`, copy it out of the container (WAL mode, so take all three files) and query it read-only:
   ```
   mkdir -p /tmp/botdb && for f in bot.db bot.db-wal bot.db-shm; do docker compose cp bot:/data/$f /tmp/botdb/$f; done
   sqlite3 /tmp/botdb/bot.db "select m.id, u.role, m.direction, m.text from messages m join users u on u.id = m.user_id order by m.id"
   ```
2. Prefer the replies the client or Harshit **complained about**, plus a spread of normal ones. Keep his
   original wording.
3. Write `expected` from the docs, not from the bot's reply, so the eval doesn't reward imitating it.
4. Real business data (customer names, amounts) stays out of the repo. Replace names with made-up ones that
   keep the same shape.
5. Regenerate `cases.md` (`python3 eval/qa/gen_cases_md.py`), have Harshit review the new cases, then `make eval-approve`.

## How to run (from `bot/`; every target except `eval-approve` costs money)
```
make eval-approve                 # after any change to cmd/eval/* or cases.json (Harshit's step; free)
make eval-selftest                # known-good/known-bad replies through the graders (~$0.20 first, then ~$0.06)
make eval-pilot                   # 5 cases × 1 rep (~$0.10–0.25)
make eval VARIANT=v2              # all cases × 2 reps (~$1.30); writes .claude/hillclimb/bot-qa/v2/
make eval-regrade VARIANT=baseline   # re-judge stored replies after a grader change (~$0.15 + $0.012/row)
node <claude-api skill>/shared/evals/report/build-report-lite.mjs ../.claude/hillclimb/bot-qa/   # report.html
```
For a new variant, also save `<name>.before.<ext>`, `<name>.<ext>`, `change.md` and `change.patch` in its
folder, as `v1/` shows. The report builder reads them.

## Lessons (things that went wrong once; don't repeat)
- **Give the judge everything the bot had.** It first wrongly failed true facts twice: once because it had only
  the case's short `expected` note, and once because it couldn't see the files the bot read. It now gets the docs
  digest plus the re-run tool evidence. Trace tool results are clipped at 6,000 chars for readability, so they
  can't serve as evidence.
- **Run the first call alone to warm the cache, then fan out.** A parallel first batch made 4 calls each pay
  the ~$0.15 judge cache write (about $0.42 wasted on 2026-11-30). Both the runner and `-regrade` now warm first.
- **One run per case isn't enough.** The same unchanged prompt forwarded the GST request in one pilot and not in
  the other. Use ≥2 reps and read per-case diffs, not just the headline.
- The harness gate covers `cmd/eval/*.go` and `cases.json`, not the bot prompt, because the prompt is what gets varied.
- `make` targets run from `bot/`. When the session's cwd is already `bot/`, use `! make …`, not `! cd bot && …`.

## Spend so far
About $3.50 in total on 2026-11-30, including the ~$0.42 wasted on cache writes. Per run: a full 58-answer run is about
$1.10–1.30, judge included.
