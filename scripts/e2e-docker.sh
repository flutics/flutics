#!/usr/bin/env bash
# Playwright smoke test against an already-built Meadow image.
# Starts a throwaway Postgres and the image, signs in, loads the shell and
# fails on uncaught page errors or console errors.
#
# MEADOW_E2E_KEEP=1 leaves the containers and network running (and prints their
# names) so you can open them in Docker Desktop or keep clicking around.
# MEADOW_E2E_AIO=1 tests the all-in-one image (scripts/build-aio.sh): it runs
# its own Postgres and creates the first admin from MEADOW_BOOTSTRAP_ADMIN_*, so
# no separate database container is started.
set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
image="${MEADOW_E2E_IMAGE:-meadow:pr2}"
port="${MEADOW_E2E_PORT:-18080}"
content_port="${MEADOW_E2E_CONTENT_PORT:-18081}"
password="${MEADOW_E2E_PASSWORD:-meadow-e2e-pass-123}"
email="${MEADOW_E2E_EMAIL:-admin@acme.test}"
aio="${MEADOW_E2E_AIO:-0}"
db=meadow-e2e-db
api=meadow-e2e-api
net=meadow-e2e

keep="${MEADOW_E2E_KEEP:-0}"
cleanup() {
  if [ "$keep" = "1" ]; then
    if docker inspect -f '{{.State.Running}}' "$api" >/dev/null 2>&1; then
      if [ "$aio" = "1" ]; then
        echo "kept $api on http://localhost:$port (MEADOW_E2E_KEEP=1)" >&2
      else
        echo "kept $api and $db on http://localhost:$port (MEADOW_E2E_KEEP=1)" >&2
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
    -e MEADOW_ENV=development \
    -e MEADOW_PUBLIC_URL="http://localhost:$port" \
    -e MEADOW_CONTENT_URL="http://localhost:$content_port" \
    -e MEADOW_BOOTSTRAP_ADMIN_EMAIL="$email" \
    -e MEADOW_BOOTSTRAP_ADMIN_PASSWORD="$password" \
    "$image" >/dev/null
else
  docker run -d --name "$db" --network "$net" \
    -e POSTGRES_USER=meadow -e POSTGRES_PASSWORD=meadow -e POSTGRES_DB=meadow \
    postgres:17-alpine >/dev/null
  for _ in $(seq 1 40); do
    docker exec "$db" pg_isready -U meadow -d meadow >/dev/null 2>&1 && break
    sleep 1
  done

  docker run -d --name "$api" --network "$net" \
    -p "$port:8080" -p "$content_port:8081" \
    -e DATABASE_URL='postgres://meadow:meadow@meadow-e2e-db:5432/meadow?sslmode=disable' \
    -e MEADOW_PUBLIC_URL="http://localhost:$port" \
    -e MEADOW_CONTENT_URL="http://localhost:$content_port" \
    -e MEADOW_SECRET='dev-insecure-secret-change-me-0123456789' \
    -e MEADOW_SEED=true -e MEADOW_SEED_PASSWORD="$password" \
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
  echo "meadow did not become ready; logs:" >&2
  docker logs "$api" 2>&1 | tail -40 >&2
  exit 1
fi

cd "$root/web"
npx playwright install chromium >/dev/null
MEADOW_E2E_URL="http://localhost:$port" MEADOW_E2E_EMAIL="$email" MEADOW_E2E_PASSWORD="$password" npx playwright test "$@"
