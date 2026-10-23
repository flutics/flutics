#!/usr/bin/env bash
# Consistent Meadow backup for single-host Compose or all-in-one Docker.
# Usage: MEADOW_DIR=/opt/meadow ./scripts/backup.sh
# Writes a timestamped directory under MEADOW_DIR/backups/ (or BACKUP_ROOT).
set -euo pipefail

MEADOW_DIR="${MEADOW_DIR:-/opt/meadow}"
BACKUP_ROOT="${BACKUP_ROOT:-$MEADOW_DIR/backups}"
STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
DEST="$BACKUP_ROOT/meadow-$STAMP"
COMPOSE="${COMPOSE:-docker compose}"
SERVICE="${SERVICE:-meadow}"

mkdir -p "$DEST"
chmod 700 "$DEST"

if [[ -f "$MEADOW_DIR/.env" ]]; then
  install -m 600 "$MEADOW_DIR/.env" "$DEST/env.copy"
fi

if [[ -d "$MEADOW_DIR/data/secret" ]]; then
  cp -a "$MEADOW_DIR/data/secret" "$DEST/secret"
fi

# All-in-one: Postgres and bundles live under ./data. Compose split-host: use pg_dump.
if [[ -d "$MEADOW_DIR/data/postgres" ]]; then
  echo "Stopping $SERVICE for a cold copy of Postgres data…" >&2
  (cd "$MEADOW_DIR" && $COMPOSE stop "$SERVICE")
  tar -C "$MEADOW_DIR/data" -czf "$DEST/data-postgres.tgz" postgres meadow secret 2>/dev/null \
    || tar -C "$MEADOW_DIR/data" -czf "$DEST/data-postgres.tgz" postgres meadow
  (cd "$MEADOW_DIR" && $COMPOSE start "$SERVICE")
else
  DUMP_URL="${MEADOW_BACKUP_DATABASE_URL:-${MEADOW_ADMIN_DATABASE_URL:-}}"
  if [[ -z "$DUMP_URL" && -f "$MEADOW_DIR/.env" ]]; then
    # shellcheck disable=SC1091
    set -a && source "$MEADOW_DIR/.env" && set +a
    DUMP_URL="${MEADOW_BACKUP_DATABASE_URL:-${MEADOW_ADMIN_DATABASE_URL:-${DATABASE_URL:-}}}"
  fi
  if [[ -z "$DUMP_URL" ]]; then
    echo "Set MEADOW_BACKUP_DATABASE_URL or run from an all-in-one host with ./data/postgres" >&2
    exit 1
  fi
  pg_dump --dbname="$DUMP_URL" -Fc -f "$DEST/meadow.dump"
  if command -v pg_dumpall >/dev/null 2>&1; then
    pg_dumpall --dbname="$DUMP_URL" --roles-only --no-role-passwords > "$DEST/roles.sql" || true
  fi
fi

if [[ -d "$MEADOW_DIR/data/meadow/bundles" ]]; then
  tar -C "$MEADOW_DIR/data/meadow" -czf "$DEST/bundles-local.tgz" bundles
fi

cat >"$DEST/README.txt" <<EOF
Meadow backup $STAMP
- env.copy: copy of .env at backup time (includes MEADOW_SECRET if set there)
- secret/: generated MEADOW_SECRET when not only in .env (all-in-one)
- meadow.dump or data-postgres.tgz: database
- bundles-local.tgz: local bundle storage (MEADOW_STORAGE=local only)
Restore: docs/hosting/backup-restore.md
EOF

echo "$DEST"
