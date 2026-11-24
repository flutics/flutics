#!/usr/bin/env bash
# Consistent Flutics backup for single-host Compose or all-in-one Docker.
# Usage: FLUTICS_DIR=/opt/flutics ./scripts/backup.sh
# Writes a timestamped directory under FLUTICS_DIR/backups/ (or BACKUP_ROOT).
set -euo pipefail

FLUTICS_DIR="${FLUTICS_DIR:-/opt/flutics}"
BACKUP_ROOT="${BACKUP_ROOT:-$FLUTICS_DIR/backups}"
STAMP="$(date -u +%Y%m%dT%H%M%SZ)"
DEST="$BACKUP_ROOT/flutics-$STAMP"
COMPOSE="${COMPOSE:-docker compose}"
SERVICE="${SERVICE:-flutics}"

mkdir -p "$DEST"
chmod 700 "$DEST"

if [[ -f "$FLUTICS_DIR/.env" ]]; then
  install -m 600 "$FLUTICS_DIR/.env" "$DEST/env.copy"
fi

if [[ -d "$FLUTICS_DIR/data/secret" ]]; then
  cp -a "$FLUTICS_DIR/data/secret" "$DEST/secret"
fi

# All-in-one: Postgres and bundles live under ./data. Compose split-host: use pg_dump.
if [[ -d "$FLUTICS_DIR/data/postgres" ]]; then
  echo "Stopping $SERVICE for a cold copy of Postgres data…" >&2
  (cd "$FLUTICS_DIR" && $COMPOSE stop "$SERVICE")
  tar -C "$FLUTICS_DIR/data" -czf "$DEST/data-postgres.tgz" postgres flutics secret 2>/dev/null \
    || tar -C "$FLUTICS_DIR/data" -czf "$DEST/data-postgres.tgz" postgres flutics
  (cd "$FLUTICS_DIR" && $COMPOSE start "$SERVICE")
else
  DUMP_URL="${FLUTICS_BACKUP_DATABASE_URL:-${FLUTICS_ADMIN_DATABASE_URL:-}}"
  if [[ -z "$DUMP_URL" && -f "$FLUTICS_DIR/.env" ]]; then
    # shellcheck disable=SC1091
    set -a && source "$FLUTICS_DIR/.env" && set +a
    DUMP_URL="${FLUTICS_BACKUP_DATABASE_URL:-${FLUTICS_ADMIN_DATABASE_URL:-${DATABASE_URL:-}}}"
  fi
  if [[ -z "$DUMP_URL" ]]; then
    echo "Set FLUTICS_BACKUP_DATABASE_URL or run from an all-in-one host with ./data/postgres" >&2
    exit 1
  fi
  pg_dump --dbname="$DUMP_URL" -Fc -f "$DEST/flutics.dump"
  if command -v pg_dumpall >/dev/null 2>&1; then
    pg_dumpall --dbname="$DUMP_URL" --roles-only --no-role-passwords > "$DEST/roles.sql" || true
  fi
fi

if [[ -d "$FLUTICS_DIR/data/flutics/bundles" ]]; then
  tar -C "$FLUTICS_DIR/data/flutics" -czf "$DEST/bundles-local.tgz" bundles
fi

cat >"$DEST/README.txt" <<EOF
Flutics backup $STAMP
- env.copy: copy of .env at backup time (includes FLUTICS_SECRET if set there)
- secret/: generated FLUTICS_SECRET when not only in .env (all-in-one)
- flutics.dump or data-postgres.tgz: database
- bundles-local.tgz: local bundle storage (FLUTICS_STORAGE=local only)
Restore: docs/hosting/backup-restore.md
EOF

echo "$DEST"
