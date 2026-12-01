# gopal-bot — Operations (M8)

How the production bot runs, and how to deploy, check, back up and fix it.

## What runs where
| | Production (server) | Development (Mac) |
|---|---|---|
| Telegram bot | **prod** bot (its own @BotFather token), the one the client uses | **dev** bot (the old token) |
| Telegram updates | webhook: `https://<PUBLIC_HOST>/tg/<derived path>` | long-polling |
| GitHub events | App webhook → `https://<PUBLIC_HOST>/gh` (HMAC-checked) | none (checks GitHub every 2 min) |
| Started with | `make prod-up` (on the server) or `make prod-deploy HOST=gopal-prod` (from the Mac); image from GHCR | `make up` (builds locally) |
| Compose files | `docker-compose.yml` + `docker-compose.prod.yml` (adds Caddy and backups) | `docker-compose.yml` |

The server is an **Oracle Cloud Always Free** VM (Ubuntu 24.04, Ampere A1), and the account is upgraded to
Pay-As-You-Go, so idle instances aren't reclaimed. Always Free resources stay free. There's no domain:
`PUBLIC_HOST` is the IPv4 address with dashes on sslip.io (`1.2.3.4` → `1-2-3-4.sslip.io`), and Caddy gets a
certificate for it.

Only the GitHub App's webhook points at prod. Don't run two bots with **the same Telegram token**: one long-polling
bot and one webhook bot can't share a token.

## First-time setup
**Harshit (Oracle console):**
1. **Account:** sign up at cloud.oracle.com and choose a home region near India (Mumbai or Hyderabad); it can't
   be changed later. Then upgrade to Pay-As-You-Go (Billing → Upgrade). Always Free resources stay $0.
2. **Instance:** Compute → Create instance:
   - image: Ubuntu 24.04
   - shape: VM.Standard.A1.Flex, 1 OCPU, 6 GB (or VM.Standard.E2.1.Micro if A1 is out of capacity)
   - a public IPv4 address
   - your SSH public key
3. **Ingress:** Networking → the VCN → Security List → add ingress rules for TCP 80 and 443 from `0.0.0.0/0`.
   Port 80 is needed for the certificate.
4. **Prod bot:** in @BotFather, `/newbot` gives the prod token. The client must open the new bot and press
   **Start**, or the bot can't message him.

**Then on the server** (Claude does this over SSH):
```sh
# Docker, plus open 80/443 in the instance firewall (Oracle's Ubuntu image allows only 22).
sudo apt-get update && sudo apt-get install -y docker.io docker-compose-v2 git make
sudo usermod -aG docker ubuntu
sudo apt-get install -y iptables-persistent
# The rule must come before Oracle's catch-all REJECT, or it never matches.
n=$(sudo iptables -L INPUT --line-numbers -n | awk '$2=="REJECT"{print $1; exit}')
sudo iptables -I INPUT "$n" -p tcp -m multiport --dports 80,443 -m state --state NEW -j ACCEPT
sudo netfilter-persistent save
# Only on E2.1.Micro (1 GB RAM): 2 GB swap as headroom. A1 needs none, and nothing is built on the server (CI does it).
sudo fallocate -l 2G /swapfile && sudo chmod 600 /swapfile && sudo mkswap /swapfile && sudo swapon /swapfile
echo '/swapfile none swap sw 0 0' | sudo tee -a /etc/fstab
git clone https://github.com/thegamer1907/gopal-v2.git ~/gopal-v2
```
Copy `bot/.env` (with the prod values below) and `bot/secrets/github-app.pem` to `~/gopal-v2/bot/` with `scp`.
Never commit them. Run `chmod 600` on both, then `sudo chown 10001:10001 secrets/github-app.pem` and
`chmod 711 secrets`. The bot runs as UID 10001 in its container, so it must own the key and be able to pass
through the folder. 711 lets it reach the file without being able to list the folder. Docker Desktop on the Mac hides this; Linux
doesn't. In the prod `.env`:
- `TELEGRAM_BOT_TOKEN`: the prod token
- `PUBLIC_HOST` and `PUBLIC_URL`
- `TELEGRAM_WEBHOOK_SECRET` and `GITHUB_WEBHOOK_SECRET`, each from `openssl rand -hex 32`
- leave `GITHUB_EVENTS_URL` empty

Then run `cd ~/gopal-v2/bot && make prod-up`.

**GitHub App** (github.com → Settings → Developer settings → GitHub Apps → the App):
- Webhook URL: `https://<PUBLIC_HOST>/gh`
- Webhook secret: the `GITHUB_WEBHOOK_SECRET` value
- Active: on

The App's Advanced tab shows each delivery and its response code: 204 is good, 401 means the secret is wrong.

**Dev bot on the Mac:** keep its old token, and clear `GITHUB_EVENTS_URL` in `bot/.env`, since the App no longer
posts to smee.

## Deploy
The server never builds. Every push to `main` that touches `bot/` runs `.github/workflows/bot-image.yml`:
1. It runs the bot's tests.
2. It builds the image for amd64 and arm64.
3. It pushes `ghcr.io/thegamer1907/gopal-bot:main` and `:sha-<commit>`.

After that workflow is green:
```sh
make prod-deploy HOST=gopal-prod    # git pull (compose/Caddy files) + pull the image + restart
```
**Roll back:** on the server, `BOT_TAG=sha-<older commit> make prod-up`. Leave `BOT_TAG` unset to follow `main`
again.

**First publish only:** GHCR packages start private. On github.com → your profile → Packages → `gopal-bot` →
Package settings, set the visibility to **Public** (the image holds no secrets), so the server can pull without
logging in.
The bot's migrations run on start, and additive changes need nothing else. A restart loses nothing:
- Telegram keeps undelivered updates for 24 h and retries.
- The inbox dedupes repeats.
- Outbox jobs resume where they stopped.

## Check
- `make prod-status HOST=…`: containers, with the bot's health, and the last backup lines.
- `make prod-logs HOST=…`: the bot's JSON logs.
- `curl https://<PUBLIC_HOST>/healthz` → `ok`.
- Telegram's view: `getWebhookInfo` shows `pending_update_count` and `last_error_message`. It needs the token in
  the URL, so run it on the server, not where shell history is shared.

## Backups and restore
- **Daily backup:** the `backup` container writes `bot-YYYY-MM-DD.db` into the `botbackups` volume, using
  `sqlite3 .backup` (safe while the bot writes) plus an integrity check. It keeps 14 days.
- **Off-box copy:** `make prod-backup-pull HOST=…` copies the newest one to `bot/backups/latest.db` on the Mac.
  Do this weekly, and before risky deploys.
- **Restore drill** (prove a backup boots), on the Mac:
  `mkdir -p /tmp/restore && cp backups/latest.db /tmp/restore/bot.db`,
  then `DATA_DIR=/tmp/restore TELEGRAM_API_BASE=http://127.0.0.1:1 go run ./cmd/gopal-bot`. It should get past
  "gopal-bot starting" and fail only on Telegram.
- **Real restore** on the server:
  1. `make prod-up` once, then `docker compose … stop bot`.
  2. Copy the backup into the `botdata` volume as `bot.db`, deleting `bot.db-wal` and `bot.db-shm`.
  3. `docker compose … start bot`.

## Rotate a secret
- **Telegram token:** /revoke in @BotFather, update `.env`, then `make prod-up`. The bot sets the webhook again
  on start.
- **Telegram webhook secret:** update `.env`, then `make prod-up`. The path and header change together.
- **GitHub webhook secret:** change it in the App settings and in `.env` together, then `make prod-up`.
- **GitHub App key:** generate a new one in the App settings, replace `secrets/github-app.pem`, run
  `make prod-up`, then delete the old key in the App settings.
- **Anthropic or Sarvam keys:** update `.env`, then `make prod-up`.

## Common problems
| Symptom | Look at | Fix |
|---|---|---|
| Bot silent | `getWebhookInfo` `last_error_message`; `prod-logs` | certificate not issued yet (Caddy logs; port 80 must be open in both the security list and iptables); bot crashed (check that `make prod-status` shows it healthy) |
| "bad or missing secret token" in logs | someone else hitting the URL, or the secret changed without a restart | restart (`make prod-up`), which sets the webhook again |
| GitHub deliveries 401 | the App's webhook secret ≠ `GITHUB_WEBHOOK_SECRET` | set them equal |
| GitHub deliveries fail entirely | the server is down or the URL is wrong | requests still move: the bot checks GitHub every 2 minutes |
| Instance stopped by Oracle | the console | the account must be Pay-As-You-Go; start the instance; Docker restarts the containers |
| A request stuck | `/requests` in the admin chat; `prod-logs` | `/cancel <n>` or `/done <n>` (see bot/CLAUDE.md) |
