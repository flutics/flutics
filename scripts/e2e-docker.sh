#!/usr/bin/env bash
# Playwright smoke test against an already-built Flutics image.
# Starts a throwaway Postgres and the image, signs in, loads the shell and
# fails on uncaught page errors or console errors.
#
# FLUTICS_E2E_KEEP=1 leaves the containers and network running (and prints their
# names) so you can open them in Docker Desktop or keep clicking around.
# FLUTICS_E2E_AIO=1 tests the all-in-one image (scripts/build-aio.sh): it runs
# its own Postgres and creates the first admin from FLUTICS_BOOTSTRAP_ADMIN_*, so
# no separate database container is started.
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
image="${FLUTICS_E2E_IMAGE:-flutics:pr2}"
port="${FLUTICS_E2E_PORT:-18080}"
content_port="${FLUTICS_E2E_CONTENT_PORT:-18081}"
password="${FLUTICS_E2E_PASSWORD:-flutics-e2e-pass-123}"
email="${FLUTICS_E2E_EMAIL:-admin@acme.test}"
aio="${FLUTICS_E2E_AIO:-0}"
db=flutics-e2e-db
api=flutics-e2e-api
net=flutics-e2e

keep="${FLUTICS_E2E_KEEP:-0}"
cleanup() {
  if [ "$keep" = "1" ]; then
    if docker inspect -f '{{.State.Running}}' "$api" >/dev/null 2>&1; then
      if [ "$aio" = "1" ]; then
        echo "kept $api on http://localhost:$port (FLUTICS_E2E_KEEP=1)" >&2
      else
        echo "kept $api and $db on http://localhost:$port (FLUTICS_E2E_KEEP=1)" >&2
      fi
    fi
    return
  fi
  docker rm -f "$api" "$db" >/dev/null 2>&1 || true
  docker network rm "$net" >/dev/null 2>&1 || true
}
trap cleanup EXIT
# Always start clean; keep only changes whether we tear down at the end.
docker rm -f "$api" "$db" >/dev/null 2>&1 || true
docker network rm "$net" >/dev/null 2>&1 || true

docker network create "$net" >/dev/null
if [ "$aio" = "1" ]; then
  # The aio entrypoint starts Postgres itself and requires the bootstrap admin.
  docker run -d --name "$api" --network "$net" \
    -p "$port:8080" -p "$content_port:8081" \
    -e FLUTICS_ENV=development \
    -e FLUTICS_DISABLE_RATE_LIMIT=true \
    -e FLUTICS_PUBLIC_URL="http://localhost:$port" \
    -e FLUTICS_CONTENT_URL="http://localhost:$content_port" \
    -e FLUTICS_BOOTSTRAP_ADMIN_EMAIL="$email" \
    -e FLUTICS_BOOTSTRAP_ADMIN_PASSWORD="$password" \
    -e FLUTICS_TELEMETRY=off \
    "$image" >/dev/null
else
  docker run -d --name "$db" --network "$net" \
    -e POSTGRES_USER=flutics -e POSTGRES_PASSWORD=flutics -e POSTGRES_DB=flutics \
    postgres:17-alpine >/dev/null
  for _ in $(seq 1 40); do
    docker exec "$db" pg_isready -U flutics -d flutics >/dev/null 2>&1 && break
    sleep 1
  done

  docker run -d --name "$api" --network "$net" \
    -p "$port:8080" -p "$content_port:8081" \
    -e DATABASE_URL='postgres://flutics:flutics@flutics-e2e-db:5432/flutics?sslmode=disable' \
    -e FLUTICS_PUBLIC_URL="http://localhost:$port" \
    -e FLUTICS_CONTENT_URL="http://localhost:$content_port" \
    -e FLUTICS_SECRET='dev-insecure-secret-change-me-0123456789' \
    -e FLUTICS_DISABLE_RATE_LIMIT=true \
    -e FLUTICS_SEED=true -e FLUTICS_SEED_PASSWORD="$password" \
    -e FLUTICS_TELEMETRY=off \
    "$image" >/dev/null
fi

ready=0
for _ in $(seq 1 60); do
  if [ "$(curl -s -o /dev/null -w '%{http_code}' "http://localhost:$port/readyz" || true)" = "200" ]; then
    ready=1
    break
  fi
  sleep 1
done
if [ "$ready" != "1" ]; then
  echo "flutics did not become ready; logs:" >&2
  docker logs "$api" 2>&1 | tail -40 >&2
  exit 1
fi

cd "$root/web"
npx playwright install chromium >/dev/null
FLUTICS_E2E_URL="http://localhost:$port" FLUTICS_E2E_EMAIL="$email" FLUTICS_E2E_PASSWORD="$password" npx playwright test "$@"
