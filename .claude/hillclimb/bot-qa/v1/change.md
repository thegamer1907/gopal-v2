# v1: forward every request right away, forward follow-ups, never promise; length limit also on plain-text replies

Harshit's decisions after the pilot (2026-11-30), plus two baseline failures:
- Prompt: call notify_admin right away even when a request is unclear (put the open question in the note; may also ask the client); forward follow-ups such as "kab tak ho jayega?"; never promise that a change will be made or when (baseline: `req-month-filter-devanagari` rep0 promised "naya version aane par mil jayega").
- Code (`agent.go`): the word limit now also bounces a reply the model wrote as plain text instead of calling `reply` (baseline: `admin-schema-change` rep0 went out at 105 words with bullets).
