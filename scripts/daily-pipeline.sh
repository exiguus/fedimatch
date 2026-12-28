#!/usr/bin/env bash
# fedimatch daily pipeline: crawl -> maps -> match -> sitegen.
# Schedule from host cron in the early morning, hours before the daily
# notify job (see crontab.example). Gentle by construction: the crawler enforces
# robots.txt, delays, request budgets and the 10/10 hard caps.
set -euo pipefail

source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
fedimatch_project_root
fedimatch_lock pipeline

docker compose run --rm --no-deps fedimatch run
