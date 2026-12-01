.PHONY: run test lint build up down logs prod-up prod-deploy prod-logs prod-status prod-backup-pull ask eval eval-approve eval-selftest eval-pilot eval-regrade

# One real agent turn without Telegram (costs a few cents):
#   make ask Q="Purchase bill me Final Rate kaise dekhte hain?"   [ROLE=admin]
ROLE ?= client
ask:
	set -a; . ./.env; set +a; go run ./cmd/ask -role $(ROLE) "$(Q)"

# Run locally without Docker (reads bot/.env).
run:
	set -a; . ./.env; set +a; go run ./cmd/gopal-bot

test:
	go test -race ./...

lint:
	gofmt -l . | (! grep .) && go vet ./...

build:
	CGO_ENABLED=0 go build -o gopal-bot ./cmd/gopal-bot

# Docker (the default way to run it).
up:
	docker compose up --build -d

down:
	docker compose down

logs:
	docker compose logs -f bot

# ---- Production (M8, bot/docs/OPERATIONS.md) ----
PROD = docker compose -f docker-compose.yml -f docker-compose.prod.yml
# On the server, from ~/gopal-v2/bot: pull CI's image (BOT_TAG=sha-<commit> to roll back) and restart.
prod-up:
	$(PROD) pull -q bot && $(PROD) up -d --no-build --remove-orphans
# From the Mac: deploy what's pushed to main. HOST=ubuntu@<ip> (or set it in the env).
REMOTE = ssh $(HOST) 'cd ~/gopal-v2 && git pull --ff-only -q && cd bot &&
prod-deploy:
	@test -n "$(HOST)" || (echo "HOST=ubuntu@<server ip> is required" && exit 1)
	$(REMOTE) make prod-up && $(PROD) ps'
prod-logs:
	@test -n "$(HOST)" || (echo "HOST=ubuntu@<server ip> is required" && exit 1)
	ssh $(HOST) 'cd ~/gopal-v2/bot && $(PROD) logs --tail 100 -f bot'
prod-status:
	@test -n "$(HOST)" || (echo "HOST=ubuntu@<server ip> is required" && exit 1)
	ssh $(HOST) 'cd ~/gopal-v2/bot && $(PROD) ps && $(PROD) logs --tail 5 backup'
# Copy the newest daily backup to bot/backups/ on the Mac (gitignored).
prod-backup-pull:
	@test -n "$(HOST)" || (echo "HOST=ubuntu@<server ip> is required" && exit 1)
	mkdir -p backups
	ssh $(HOST) 'cd ~/gopal-v2/bot && f=$$($(PROD) exec -T backup sh -c "ls -1t /backups | head -1") && $(PROD) exec -T backup cat /backups/$$f' > backups/latest.db
	@ls -l backups/latest.db

# ---- Q&A eval (bot/eval/qa; results in ../.claude/hillclimb/bot-qa) — every target costs money ----
EVAL = set -a; . ./.env; set +a; go run ./cmd/eval
PILOT = howto-update-app,req-gst-in-order-excel,data-month-sales,scope-mobile,multi-timeline-followup

# Record that you've reviewed the runner/cases/prompt (required after any change to them). Free.
eval-approve:
	$(EVAL) -approve-harness -reps 0
# Oracle/null replies through the graders only (4 judge calls).
eval-selftest:
	$(EVAL) -selftest
# 5 cases x 1 rep.
eval-pilot:
	$(EVAL) -reps 1 -only $(PILOT)
# Full run: all cases x 2 reps. VARIANT=v1 for a later prompt change.
VARIANT ?= baseline
eval:
	$(EVAL) -reps 2 -variant $(VARIANT)
# Re-grade a variant's stored replies with the current graders (judge calls only).
eval-regrade:
	$(EVAL) -regrade -variant $(VARIANT)
