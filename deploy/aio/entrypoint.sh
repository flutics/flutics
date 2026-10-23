#!/bin/sh
set -eu

die() {
  echo "meadow-aio: $*" >&2
  exit 1
}

rand_hex() {
  # ponytail: busybox od — no openssl package required
  od -An -N"$1" -tx1 /dev/urandom | tr -d ' \n'
}

PGDATA=/data/postgres
PW_FILE="$PGDATA/.meadow_pw"
SECRET_FILE=/data/secret/meadow_secret

mkdir -p "$PGDATA" /data/meadow /data/secret
chown postgres:postgres "$PGDATA"
chown meadow:meadow /data/meadow
chmod 700 /data/secret

if [ ! -f "$PGDATA/PG_VERSION" ]; then
  echo "meadow-aio: initializing Postgres in $PGDATA"
  su-exec postgres initdb -D "$PGDATA" --encoding=UTF8 --locale=C
  {
    echo "listen_addresses = '127.0.0.1'"
    echo "unix_socket_directories = '$PGDATA'"
  } >> "$PGDATA/postgresql.conf"
  if ! grep -q 'meadow-aio-postgres-backup' "$PGDATA/pg_hba.conf" 2>/dev/null; then
    {
      echo '# meadow-aio-postgres-backup: local superuser for pg_dump'
      echo 'host all postgres 127.0.0.1/32 trust'
    } >> "$PGDATA/pg_hba.conf"
  fi
  su-exec postgres postgres -D "$PGDATA" &
  pg_pid=$!
  for _ in $(seq 1 60); do
    if su-exec postgres pg_isready -h 127.0.0.1 -p 5432 -q 2>/dev/null; then
      break
    fi
    if ! kill -0 "$pg_pid" 2>/dev/null; then
      die "Postgres exited during first-time setup"
    fi
    sleep 1
  done
  su-exec postgres pg_isready -h 127.0.0.1 -p 5432 -q || die "Postgres did not become ready during init"

  db_pw=$(rand_hex 16)
  umask 077
  printf '%s' "$db_pw" > "$PW_FILE"
  chown postgres:postgres "$PW_FILE"
  chmod 600 "$PW_FILE"

  su-exec postgres psql -v ON_ERROR_STOP=1 -h 127.0.0.1 postgres <<EOSQL
CREATE ROLE meadow WITH LOGIN PASSWORD '${db_pw}' CREATEROLE;
CREATE DATABASE meadow OWNER meadow;
EOSQL

  kill -TERM "$pg_pid" 2>/dev/null || true
  wait "$pg_pid" 2>/dev/null || true
  for _ in $(seq 1 30); do
    su-exec postgres pg_isready -h 127.0.0.1 -p 5432 -q 2>/dev/null && break
    ! kill -0 "$pg_pid" 2>/dev/null && break
    sleep 1
  done
fi

[ -f "$PW_FILE" ] || die "missing $PW_FILE (corrupt /data/postgres?)"

if [ -f "$PGDATA/pg_hba.conf" ] && ! grep -q 'meadow-aio-postgres-backup' "$PGDATA/pg_hba.conf" 2>/dev/null; then
  {
    echo '# meadow-aio-postgres-backup: local superuser for pg_dump'
    echo 'host all postgres 127.0.0.1/32 trust'
  } >> "$PGDATA/pg_hba.conf"
fi

if [ -z "${MEADOW_SECRET:-}" ]; then
  if [ -f "$SECRET_FILE" ]; then
    MEADOW_SECRET=$(tr -d '\n' < "$SECRET_FILE")
  else
    MEADOW_SECRET=$(rand_hex 32)
    umask 077
    printf '%s' "$MEADOW_SECRET" > "$SECRET_FILE"
    chmod 600 "$SECRET_FILE"
    echo "meadow-aio: generated MEADOW_SECRET in $SECRET_FILE — back up the /data volume"
  fi
fi
export MEADOW_SECRET

[ -n "${MEADOW_PUBLIC_URL:-}" ] || die "MEADOW_PUBLIC_URL is required (https://your-app-host)"
[ -n "${MEADOW_CONTENT_URL:-}" ] || die "MEADOW_CONTENT_URL is required (https://your-content-host on a different registrable domain)"
[ -n "${MEADOW_BOOTSTRAP_ADMIN_EMAIL:-}" ] || die "MEADOW_BOOTSTRAP_ADMIN_EMAIL is required"
[ -n "${MEADOW_BOOTSTRAP_ADMIN_PASSWORD:-}" ] || die "MEADOW_BOOTSTRAP_ADMIN_PASSWORD is required"

db_pw=$(tr -d '\n' < "$PW_FILE")
export MEADOW_ENV="${MEADOW_ENV:-production}"
export MEADOW_DB_ALLOW_INSECURE="${MEADOW_DB_ALLOW_INSECURE:-true}"
export MEADOW_TELEMETRY="${MEADOW_TELEMETRY:-off}"
export MEADOW_TRUSTED_PROXIES="${MEADOW_TRUSTED_PROXIES:-private}"
export MEADOW_STORAGE="${MEADOW_STORAGE:-postgres}"
export MEADOW_RATE_LIMIT_BACKEND="${MEADOW_RATE_LIMIT_BACKEND:-postgres}"
export DATABASE_URL="${DATABASE_URL:-postgres://meadow:${db_pw}@127.0.0.1:5432/meadow?sslmode=disable}"
export MEADOW_BACKUP_DATABASE_URL="${MEADOW_BACKUP_DATABASE_URL:-postgres://postgres@127.0.0.1:5432/meadow?sslmode=disable}"

su-exec postgres postgres -D "$PGDATA" &
PG_PID=$!

for _ in $(seq 1 60); do
  if su-exec postgres pg_isready -h 127.0.0.1 -p 5432 -q 2>/dev/null; then
    break
  fi
  if ! kill -0 "$PG_PID" 2>/dev/null; then
    die "Postgres failed to start"
  fi
  sleep 1
done
su-exec postgres pg_isready -h 127.0.0.1 -p 5432 -q || die "Postgres not ready"

shutdown() {
  if [ -n "${MEADOW_PID:-}" ] && kill -0 "$MEADOW_PID" 2>/dev/null; then
    kill -TERM "$MEADOW_PID" 2>/dev/null || true
    wait "$MEADOW_PID" 2>/dev/null || true
  fi
  if kill -0 "$PG_PID" 2>/dev/null; then
    su-exec postgres pg_ctl -D "$PGDATA" -m fast -w stop 2>/dev/null || kill -TERM "$PG_PID" 2>/dev/null || true
    wait "$PG_PID" 2>/dev/null || true
  fi
}

trap 'shutdown; exit 0' TERM INT

su-exec meadow meadow-server &
MEADOW_PID=$!

while :; do
  if ! kill -0 "$PG_PID" 2>/dev/null; then
    echo "meadow-aio: Postgres exited" >&2
    shutdown
    exit 1
  fi
  if ! kill -0 "$MEADOW_PID" 2>/dev/null; then
    echo "meadow-aio: meadow-server exited" >&2
    shutdown
    exit 1
  fi
  sleep 2
done
