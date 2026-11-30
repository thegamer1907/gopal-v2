#!/usr/bin/env bash
# Runs the app from one checkout in dev mode on its own freshly seeded fake database,
# shoots the demo (demo.mjs), and stops the app again. CI runs it twice: on main
# ("before") and on the PR ("after"). Linux only (xvfb, webkit2_41).
#
#   PLAN=plan.json OUT=demo bash e2e/run-demo.sh <checkout dir> <before|after>
set -euo pipefail
APP_DIR=$(cd "$1" && pwd)
LABEL=$2
E2E=$(cd "$(dirname "$0")" && pwd)
CFG=/tmp/gopal-config-$LABEL
LOG=/tmp/wails-$LABEL.log

# Each version seeds with its own code, so the database matches its own migrations.
rm -rf "$CFG" && mkdir -p "$CFG/gopal-v2"
(cd "$APP_DIR" && go run ./cmd/seed -out "$CFG/gopal-v2/inventory.db")

# setsid makes the app (xvfb-run, wails, vite, the app binary) a process group of its own,
# whose id is APP_PID, so stop() can end all of it without touching this script or the
# CI runner. It must be started directly (not in a subshell), or $! isn't the leader.
cd "$APP_DIR"
XDG_CONFIG_HOME=$CFG setsid xvfb-run -a wails dev -tags webkit2_41 > "$LOG" 2>&1 < /dev/null &
APP_PID=$!
cd - > /dev/null
stop() {
  if [ "$(ps -o pgid= "$APP_PID" 2>/dev/null | tr -d ' ')" = "$APP_PID" ]; then
    kill -- -"$APP_PID" 2>/dev/null || true
  fi
  pkill -f "wails dev -tags" 2>/dev/null || true
  for _ in $(seq 1 30); do
    curl -sf -o /dev/null http://localhost:34115 || return 0
    sleep 1
  done
}
trap stop EXIT

for i in $(seq 1 300); do
  if curl -sf -o /dev/null http://localhost:34115; then echo "$LABEL: app is up after ${i}s"; break; fi
  if ! kill -0 "$APP_PID" 2>/dev/null; then echo "$LABEL: app exited"; tail -60 "$LOG"; exit 1; fi
  sleep 1
  if [ "$i" = 300 ]; then echo "$LABEL: app did not start"; tail -60 "$LOG"; exit 1; fi
done

LABEL=$LABEL node "$E2E/demo.mjs" || { echo "$LABEL: demo failed"; tail -40 "$LOG"; exit 1; }
