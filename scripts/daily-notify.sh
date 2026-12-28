#!/usr/bin/env bash
# fedimatch daily notify: send the best unsent match via Telegram.
# Schedule from host cron at 12:00 noon (see crontab.example). Requires
# TELEGRAM_TOKEN and TELEGRAM_CHAT_ID in the gitignored .env file.
set -euo pipefail

source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
fedimatch_project_root
fedimatch_lock notify

docker compose run --rm --no-deps fedimatch notify
docker compose run --rm --no-deps fedimatch sitegen
