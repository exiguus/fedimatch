#!/usr/bin/env bash
# fedimatch weekly owner-profile refresh: rebuild me.md (bio, posts,
# follows, followers -> interest vector) from the home instance.
# Schedule from host cron weekly, e.g. Sundays 04:00 (see crontab.example).
set -euo pipefail

source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
fedimatch_project_root
fedimatch_lock profile

docker compose run --rm --no-deps fedimatch profile
docker compose run --rm --no-deps fedimatch sitegen
