"""Regenerate cases.md (the review view) from cases.json. Run from bot/: python3 eval/qa/gen_cases_md.py"""
import collections, json, os

here = os.path.dirname(os.path.abspath(__file__))
cases = json.load(open(os.path.join(here, "cases.json")))
cnt = collections.Counter(c["tags"][0] for c in cases)
out = ["# gopal-bot Q&A eval — cases (generated from cases.json by gen_cases_md.py; edit the JSON)", "",
       f"{len(cases)} cases. By category: " + ", ".join(f"{k} {v}" for k, v in cnt.items()) +
       f". Roles: client {sum(c['role'] == 'client' for c in cases)}, admin {sum(c['role'] == 'admin' for c in cases)}. "
       f"notify_admin expected in {sum(c['notify'] for c in cases)}.",
       "Expected facts are written from the gopal-v2 docs at the commit pinned in cmd/eval/main.go.", "",
       "| id | tags | notify? |", "|---|---|---|"]
out += [f"| {c['id']} | {', '.join(c['tags'])} | {'yes' if c['notify'] else 'no'} |" for c in cases]
for c in cases:
    out += ["", f"## {c['id']}  ({c['role']})", "", "````text"]
    out += [f"{'USER' if m['role'] == 'user' else 'BOT '}: {m['text']}" for m in c["history"]]
    out += ["````", "", f"**Expected:** {c['expected']}", f"**notify_admin expected:** {'yes' if c['notify'] else 'no'}"]
open(os.path.join(here, "cases.md"), "w").write("\n".join(out) + "\n")
print(out[2])
