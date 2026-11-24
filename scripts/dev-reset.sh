#!/usr/bin/env bash
# Drops and recreates the local dev database, then starts the server with seed data.
set -euo pipefail
cd "$(dirname "$0")/.."
DB_ADMIN_URL=${DB_ADMIN_URL:-postgres://meadow:meadow@localhost:5432/postgres}
pkill -f bin/meadow-server || true
psql "$DB_ADMIN_URL" -qc "drop database if exists meadow with (force)" -c "create database meadow"
rm -rf data
GOTOOLCHAIN=${GOTOOLCHAIN:-local} go build -o bin/meadow-server ./cmd/meadow-server
GOTOOLCHAIN=${GOTOOLCHAIN:-local} go build -o bin/flutics-server ./cmd/flutics-server
MEADOW_SEED=true nohup ./bin/meadow-server > /tmp/meadow.log 2>&1 &
for i in $(seq 1 60); do curl -sf localhost:8080/readyz >/dev/null && break; sleep 1; done
echo "meadow running: http://localhost:8080 (log: /tmp/meadow.log)"
