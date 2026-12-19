#!/usr/bin/env bash
# Starts a REAL Midaz (onboarding :3000 + transaction :3001 + infra) for the
# integration tests in test/integration/midaz.
#
# The Midaz source in MIDAZ_DIR (default: ../midaz) is NEVER modified: it is
# copied to WORK_DIR and built from there. Binaries are compiled on the host
# (go >= 1.25 via toolchain) and packaged in a small alpine image, so the
# Docker build does not need network access to Go modules.
#
# lib-auth v2.3.0 (a Midaz dependency) is no longer downloadable from the
# public Go proxy. If `go mod download` cannot fetch it, a no-op stub with the
# same API (scripts/midaz-stack/libauth-stub) is wired in with a `replace` in
# the COPY. Auth is disabled in the tests (PLUGIN_AUTH_ENABLED=false), so the
# stub does not change Midaz behaviour.
#
# Usage: scripts/midaz-up.sh        (MIDAZ_DIR=/path/to/midaz WORK_DIR=/tmp/x optional)
#        scripts/midaz-down.sh
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
MIDAZ_DIR="$(cd "${MIDAZ_DIR:-$HERE/../../midaz}" && pwd)"
WORK_DIR="${WORK_DIR:-${TMPDIR:-/tmp}/arcv-midaz-it}"
C="$WORK_DIR/src/components"

echo ">> Midaz source: $MIDAZ_DIR ($(git -C "$MIDAZ_DIR" describe --tags 2>/dev/null || echo 'no git tag'))"
echo ">> Work dir:     $WORK_DIR"

rm -rf "$WORK_DIR" && mkdir -p "$WORK_DIR/src"
(cd "$MIDAZ_DIR" && tar cf - --exclude=.git --exclude=node_modules --exclude=components/console .) | tar xf - -C "$WORK_DIR/src"
chmod -R a+rX "$WORK_DIR/src"
for d in infra onboarding transaction; do cp "$C/$d/.env.example" "$C/$d/.env"; done

cd "$WORK_DIR/src"
if ! go mod download github.com/LerianStudio/lib-auth/v2 >/dev/null 2>&1; then
  echo ">> lib-auth not downloadable: using no-op stub (auth is disabled in tests)"
  cp -r "$HERE/midaz-stack/libauth-stub" "$WORK_DIR/libauth-stub"
  go mod edit -replace "github.com/LerianStudio/lib-auth/v2=$WORK_DIR/libauth-stub"
fi

for svc in onboarding transaction; do
  echo ">> building $svc"
  ctx="$WORK_DIR/img-$svc"; mkdir -p "$ctx"
  CGO_ENABLED=0 GOOS=linux go build -tags netgo -o "$ctx/app" "./components/$svc/cmd/app"
  cp -r "components/$svc/migrations" "$ctx/migrations"
  printf 'FROM alpine:3\nCOPY app /app\nCOPY migrations /components/%s/migrations\nENTRYPOINT ["/app"]\n' "$svc" > "$ctx/Dockerfile"
  docker build -q -t "arcv-it/midaz-$svc:local" "$ctx" >/dev/null
  printf 'services:\n  %s:\n    image: arcv-it/midaz-%s:local\n    build: !reset null\n    volumes: !reset []\n' "$svc" "$svc" > "$C/$svc/docker-compose.override.yml"
done

echo ">> starting infra"
(cd "$C/infra" && docker compose up -d)
for i in $(seq 1 60); do
  [ "$(docker inspect -f '{{.State.Health.Status}}' midaz-postgres-primary 2>/dev/null)" = healthy ] && break; sleep 2
done
# init.sql creates the onboarding/transaction databases; make sure it ran.
docker exec -i midaz-postgres-primary psql -p 5701 -U midaz -d postgres -tc \
  "SELECT 1 FROM pg_database WHERE datname='transaction'" | grep -q 1 \
  || docker exec -i midaz-postgres-primary psql -p 5701 -U midaz -d postgres < "$C/infra/postgres/init.sql" >/dev/null

echo ">> starting onboarding + transaction"
(cd "$C/onboarding" && docker compose up -d)
(cd "$C/transaction" && docker compose up -d)

for url in http://localhost:3000/health http://localhost:3001/health; do
  for i in $(seq 1 60); do curl -fs "$url" >/dev/null && break; sleep 2; done
  curl -fs "$url" >/dev/null || { echo "!! $url not healthy"; exit 1; }
done
echo ">> Midaz is up. Run: go test -tags integration -count=1 -v ./test/integration/..."
