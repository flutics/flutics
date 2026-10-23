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

AIO_DATA="${MEADOW_AIO_DATA_DIR:-/data}"
PGDATA="$AIO_DATA/postgres"
PW_FILE="$PGDATA/.meadow_pw"
BACKUP_PW_FILE="$PGDATA/.backup_pw"
SECRET_FILE="$AIO_DATA/secret/meadow_secret"

. "${MEADOW_AIO_DEPLOY_DIR:-/deploy/aio}/pg_auth.sh"

mkdir -p "$PGDATA" "$AIO_DATA/meadow" "$AIO_DATA/secret"
chown postgres:postgres "$PGDATA"
chown meadow:meadow "$AIO_DATA/meadow"
chmod 700 "$AIO_DATA/secret"
export MEADOW_DATA_DIR="${MEADOW_DATA_DIR:-$AIO_DATA/meadow}"

if [ ! -f "$PGDATA/PG_VERSION" ]; then
  echo "meadow-aio: initializing Postgres in $PGDATA"
  su-exec postgres initdb -D "$PGDATA" --encoding=UTF8 --locale=C \
    --auth-local=peer --auth-host=scram-sha-256
  {
    echo "listen_addresses = '127.0.0.1'"
    echo "unix_socket_directories = '$PGDATA'"
    echo "password_encryption = 'scram-sha-256'"
    echo "port = ${AIO_PG_PORT}"
  } >> "$PGDATA/postgresql.conf"
  su-exec postgres postgres -D "$PGDATA" &
  pg_pid=$!
  for _ in $(seq 1 60); do
    if aio_pg_isready 2>/dev/null; then
      break
    fi
    if ! kill -0 "$pg_pid" 2>/dev/null; then
      die "Postgres exited during first-time setup"
    fi
    sleep 1
  done
  aio_pg_isready || die "Postgres did not become ready during init"

  db_pw=$(rand_hex 16)
  aio_secret_write "$PW_FILE" "$db_pw"
  backup_pw=$(rand_hex 16)
  aio_secret_write "$BACKUP_PW_FILE" "$backup_pw"
  postgres_pw=$(rand_hex 16)
  aio_secret_write "$PGDATA/.postgres_pw" "$postgres_pw"

  aio_psql_admin <<EOSQL
ALTER ROLE postgres PASSWORD '${postgres_pw}';
CREATE ROLE meadow WITH LOGIN PASSWORD '${db_pw}' CREATEROLE;
CREATE DATABASE meadow OWNER meadow;
CREATE ROLE ${AIO_BACKUP_ROLE} LOGIN BYPASSRLS PASSWORD '${backup_pw}';
GRANT pg_read_all_data TO ${AIO_BACKUP_ROLE};
GRANT CONNECT ON DATABASE meadow TO ${AIO_BACKUP_ROLE};
EOSQL

  aio_pg_hba_harden || true
  su-exec postgres pg_ctl -D "$PGDATA" reload 2>/dev/null || true

  kill -TERM "$pg_pid" 2>/dev/null || true
  wait "$pg_pid" 2>/dev/null || true
  for _ in $(seq 1 30); do
    aio_pg_isready 2>/dev/null && break
    ! kill -0 "$pg_pid" 2>/dev/null && break
    sleep 1
  done
fi

[ -f "$PW_FILE" ] || die "missing $PW_FILE (corrupt /data/postgres?)"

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

su-exec postgres postgres -D "$PGDATA" &
PG_PID=$!

for _ in $(seq 1 60); do
  if aio_pg_isready 2>/dev/null; then
    break
  fi
  if ! kill -0 "$PG_PID" 2>/dev/null; then
    die "Postgres failed to start"
  fi
  sleep 1
done
aio_pg_isready || die "Postgres not ready"

db_pw=$(aio_secret_read "$PW_FILE")
aio_pg_ensure_auth "$db_pw"

backup_pw=$(aio_secret_read "$BACKUP_PW_FILE")
export MEADOW_ENV="${MEADOW_ENV:-production}"
export MEADOW_DB_ALLOW_INSECURE="${MEADOW_DB_ALLOW_INSECURE:-true}"
export MEADOW_TELEMETRY="${MEADOW_TELEMETRY:-off}"
export MEADOW_TRUSTED_PROXIES="${MEADOW_TRUSTED_PROXIES:-private}"
export MEADOW_STORAGE="${MEADOW_STORAGE:-postgres}"
export MEADOW_RATE_LIMIT_BACKEND="${MEADOW_RATE_LIMIT_BACKEND:-postgres}"
export DATABASE_URL="${DATABASE_URL:-postgres://meadow:${db_pw}@127.0.0.1:${AIO_PG_PORT}/meadow?sslmode=disable}"
export MEADOW_BACKUP_DATABASE_URL="${MEADOW_BACKUP_DATABASE_URL:-postgres://${AIO_BACKUP_ROLE}:${backup_pw}@127.0.0.1:${AIO_PG_PORT}/meadow?sslmode=disable}"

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
