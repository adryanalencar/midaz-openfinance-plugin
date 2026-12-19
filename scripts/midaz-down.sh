#!/usr/bin/env bash
# Stops the Midaz started by scripts/midaz-up.sh and removes its volumes.
set -euo pipefail
WORK_DIR="${WORK_DIR:-${TMPDIR:-/tmp}/arcv-midaz-it}"
C="$WORK_DIR/src/components"
for d in transaction onboarding infra; do
  [ -d "$C/$d" ] && (cd "$C/$d" && docker compose down -v --remove-orphans) || true
done
