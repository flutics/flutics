#!/bin/sh
# Integration checks for flutics-aio Postgres auth (no Docker). Used from Go tests and CI.
set -eu

ROOT="$(cd "$(dirname "$0")" && pwd)"
. "$ROOT/pg_auth.sh"

PGPORT="${FLUTICS_AIO_PG_PORT:-55432}"
export PGPORT

rand_hex() {
  od -An -N"$1" -tx1 /dev/urandom | tr -d ' \n'
}

pg_wait() {
  for _ in $(seq 1 60); do
    if pg_isready -h "$PGDATA" -p "$PGPORT" -q 2>/dev/null; then
      return 0
    fi
    sleep 1
  done
  return 1
}

pg_start() {
  pg_ctl -D "$PGDATA" -w -l "$PGDATA/server.log" start
}

pg_stop() {
  pg_ctl -D "$PGDATA" -m fast -w stop 2>/dev/null || true
}

hba_no_trust() {
  ! grep -E '[[:space:]]trust[[:space:]]*$' "$PGDATA/pg_hba.conf" 2>/dev/null
}

run_backup_dump() {
  _backup_pw="$(aio_secret_read "$PGDATA/.backup_pw")"
  pg_dump \
    "postgres://${AIO_BACKUP_ROLE}:${_backup_pw}@127.0.0.1:${PGPORT}/flutics?sslmode=disable" \
    -Fc -f "$1"
}

case "${1:-}" in
  fresh)
    PGDATA="$2"
    PW_FILE="$PGDATA/.flutics_pw"
    export AIO_PG_ADMIN_SOCKET="$PGDATA"
    initdb -D "$PGDATA" --encoding=UTF8 --locale=C --auth-local=peer --auth-host=scram-sha-256
    {
      echo "listen_addresses = '127.0.0.1'"
      echo "unix_socket_directories = '$PGDATA'"
      echo "password_encryption = 'scram-sha-256'"
      echo "port = $PGPORT"
    } >> "$PGDATA/postgresql.conf"
    pg_start
    _flutics_pw="$(rand_hex 16)"
    printf '%s' "$_flutics_pw" > "$PW_FILE"
    chmod 600 "$PW_FILE"
    psql -h "$PGDATA" -p "$PGPORT" -v ON_ERROR_STOP=1 postgres <<EOSQL
CREATE ROLE flutics WITH LOGIN PASSWORD '${_flutics_pw}' CREATEROLE;
CREATE DATABASE flutics OWNER flutics;
EOSQL
    aio_pg_ensure_auth "$_flutics_pw"
    hba_no_trust || exit 2
    _dump="$PGDATA/test.dump"
    run_backup_dump "$_dump"
    [ -s "$_dump" ] || exit 3
    _flutics_pw="$(aio_secret_read "$PW_FILE")"
    psql "postgres://flutics:${_flutics_pw}@127.0.0.1:${PGPORT}/flutics?sslmode=disable" -c 'select 1' >/dev/null
    _hba_hash="$(sha256sum "$PGDATA/pg_hba.conf" | awk '{print $1}')"
    aio_pg_ensure_auth "$_flutics_pw"
    [ "$(sha256sum "$PGDATA/pg_hba.conf" | awk '{print $1}')" = "$_hba_hash" ] || exit 4
    pg_stop
    ;;
  legacy)
    PGDATA="$2"
    PW_FILE="$PGDATA/.flutics_pw"
    export AIO_PG_ADMIN_SOCKET="$PGDATA"
    initdb -D "$PGDATA" --encoding=UTF8 --locale=C
    {
      echo "listen_addresses = '127.0.0.1'"
      echo "unix_socket_directories = '$PGDATA'"
      echo "port = $PGPORT"
    } >> "$PGDATA/postgresql.conf"
    {
      echo '# flutics-aio-postgres-backup: local superuser for pg_dump'
      echo 'host all postgres 127.0.0.1/32 trust'
    } >> "$PGDATA/pg_hba.conf"
    pg_start
    _flutics_pw="$(rand_hex 16)"
    printf '%s' "$_flutics_pw" > "$PW_FILE"
    chmod 600 "$PW_FILE"
    psql -h "$PGDATA" -p "$PGPORT" -v ON_ERROR_STOP=1 postgres <<EOSQL
CREATE ROLE flutics WITH LOGIN PASSWORD '${_flutics_pw}' CREATEROLE;
CREATE DATABASE flutics OWNER flutics;
EOSQL
    pg_stop
    pg_start
    aio_pg_ensure_auth "$_flutics_pw"
    hba_no_trust || exit 2
    _dump="$PGDATA/test.dump"
    run_backup_dump "$_dump"
    [ -s "$_dump" ] || exit 3
    _flutics_pw="$(aio_secret_read "$PW_FILE")"
    psql "postgres://flutics:${_flutics_pw}@127.0.0.1:${PGPORT}/flutics?sslmode=disable" -c 'select 1' >/dev/null
    _hba_hash="$(sha256sum "$PGDATA/pg_hba.conf" | awk '{print $1}')"
    aio_pg_ensure_auth "$_flutics_pw"
    [ "$(sha256sum "$PGDATA/pg_hba.conf" | awk '{print $1}')" = "$_hba_hash" ] || exit 4
    pg_stop
    ;;
  *)
    echo "usage: $0 fresh|legacy <pgdata-dir>" >&2
    exit 1
    ;;
esac
