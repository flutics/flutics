#!/usr/bin/env bash
# Real-Postgres migration checks (postgres:16-alpine, same major as flutics-cloud/deploy/compose.yaml).
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

SERVER_ONLY=false
for arg in "$@"; do
  case "$arg" in
    --server-only) SERVER_ONLY=true ;;
  esac
done

PG_CID=flutics-mig-test-pg
PG_PORT="${FLUTICS_MIG_TEST_PORT:-55432}"
DBNAME=flutics_mig_srv_pre55

if [[ "$SERVER_ONLY" == "false" ]]; then
  docker rm -f "$PG_CID" 2>/dev/null || true
  docker run -d --name "$PG_CID" \
    -e POSTGRES_PASSWORD=test \
    -e POSTGRES_USER=postgres \
    -e POSTGRES_DB=postgres \
    -p "${PG_PORT}:5432" \
    postgres:16-alpine
  for _ in $(seq 1 60); do
    if docker exec "$PG_CID" pg_isready -U postgres -d postgres >/dev/null 2>&1; then
      break
    fi
    sleep 1
  done
  export FLUTICS_TEST_DATABASE_URL="postgres://postgres:test@127.0.0.1:${PG_PORT}/postgres?sslmode=disable"

  echo "=== go test: integration migrations ==="
  go test ./internal/db/ -run '^TestIntegrationMigrations' -count=1 -v
fi

ADMIN_URL="${FLUTICS_TEST_DATABASE_URL:?FLUTICS_TEST_DATABASE_URL required}"
ADMIN_NO_QUERY="${ADMIN_URL%%\?*}"
BASE="${ADMIN_NO_QUERY%/*}/${DBNAME}"
if [[ "$ADMIN_URL" == *"?"* ]]; then
  BASE+="?${ADMIN_URL#*\?}"
fi

psql "$ADMIN_URL" -v ON_ERROR_STOP=1 -c "drop database if exists ${DBNAME} with (force);"
psql "$ADMIN_URL" -v ON_ERROR_STOP=1 -c "create database ${DBNAME};"

export FLUTICS_MIG_PREPARE_ONLY=1
export FLUTICS_MIG_DATABASE="$DBNAME"
export FLUTICS_TEST_DATABASE_URL="$ADMIN_URL"
go test ./internal/db/ -run '^TestIntegrationLeaveDatabaseAtPre0055$' -count=1 -v

echo "=== flutics-server -migrate: pre-0055 -> head ==="
go build -o /tmp/flutics-server-migtest ./cmd/flutics-server
export FLUTICS_DATABASE_URL="$BASE"
export FLUTICS_SECRET=0123456789abcdef0123456789abcdef
export FLUTICS_PUBLIC_URL=http://127.0.0.1:8080
export FLUTICS_CONTENT_URL=http://127.0.0.1:8081
export FLUTICS_ENV=development
export FLUTICS_SEED=false
export FLUTICS_INSECURE_COOKIES=true
export FLUTICS_TELEMETRY=off
export FLUTICS_UPDATE_CHECK=off
export MCP_SERVER_ENABLED=false

/tmp/flutics-server-migtest -migrate

echo "=== all migration checks passed ==="

if [[ "$SERVER_ONLY" == "false" ]]; then
  docker rm -f "$PG_CID" >/dev/null
fi