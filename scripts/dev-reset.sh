#!/usr/bin/env bash
# Drops and recreates the local dev database, then starts the server with seed data.
set -euo pipefail
cd "$(dirname "$0")/.."
DB_ADMIN_URL=${DB_ADMIN_URL:-postgres://flutics:flutics@localhost:5432/postgres}
pkill -f bin/flutics-server || true
psql "$DB_ADMIN_URL" -qc "drop database if exists flutics with (force)" -c "create database flutics"
rm -rf data
GOTOOLCHAIN=${GOTOOLCHAIN:-local} go build -o bin/flutics-server ./cmd/flutics-server
FLUTICS_TELEMETRY=off FLUTICS_SEED=true nohup ./bin/flutics-server > /tmp/flutics.log 2>&1 &
for i in $(seq 1 60); do curl -sf localhost:8080/readyz >/dev/null && break; sleep 1; done
echo "flutics running: http://localhost:8080 (log: /tmp/flutics.log)"
