#!/usr/bin/env bash
# Smoke-test transaction actions against docker compose (db + api).
set -euo pipefail
cd "$(dirname "$0")/.."

echo "==> docker compose up --build -d"
docker compose up --build -d db api

echo "==> wait for /healthz"
for i in $(seq 1 90); do
  if curl -sf http://localhost:8080/healthz >/dev/null; then
    break
  fi
  sleep 2
done
curl -sf http://localhost:8080/healthz >/dev/null || { echo "API not up"; docker compose logs api --tail=40; exit 1; }

echo "==> seed login smoke"
COOKIE_JAR=$(mktemp)
CSRF=$(curl -sf -c "$COOKIE_JAR" http://localhost:8080/api/v1/auth/csrf | sed -n 's/.*"csrf":"\([^"]*\)".*/\1/p')
curl -sf -b "$COOKIE_JAR" -c "$COOKIE_JAR" \
  -H "X-CSRF-Token: $CSRF" -H 'Content-Type: application/json' \
  -d '{"email":"admin@acme.test","password":"flutics-dev"}' \
  http://localhost:8080/api/v1/auth/login >/dev/null
rm -f "$COOKIE_JAR"

echo "==> go tests (transaction + outbox webhook)"
go test ./internal/core/... -count=1 -run 'Transaction|AfterCommit'

echo "==> done"
