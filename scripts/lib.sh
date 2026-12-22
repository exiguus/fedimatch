# Shared helpers for the fedimatch host cron scripts. Source this file from
# the job scripts; do not execute it directly.
# shellcheck shell=bash

# fedimatch_project_root changes into the compose project directory (the
# parent of the scripts directory) so docker compose finds
# docker-compose.yml and the gitignored .env file.
fedimatch_project_root() {
    cd "$(dirname "${BASH_SOURCE[0]}")/.."
}

# fedimatch_lock takes the named job lock non-blocking and exits 0 when
# another run already holds it, so overlapping cron jobs never run twice.
fedimatch_lock() {
    local job_name="$1"
    exec 9>"/tmp/fedimatch-${job_name}.lock"
    if ! flock -n 9; then
        echo "fedimatch ${job_name}: lock held by another run; skipping" >&2
        exit 0
    fi
}
