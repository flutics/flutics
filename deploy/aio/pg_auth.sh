# shellcheck shell=sh
# Flutics all-in-one Postgres auth (sourced from entrypoint.sh).
# ponytail: one marker line in pg_hba.conf is the idempotency gate.

AIO_PG_AUTH_MARKER='flutics-aio-pg-auth-v1'
AIO_BACKUP_ROLE='flutics_backup'
AIO_PG_PORT="${AIO_PG_PORT:-5432}"

aio_as_postgres() {
  if command -v su-exec >/dev/null 2>&1 && id postgres >/dev/null 2>&1; then
    su-exec postgres "$@"
  else
    "$@"
  fi
}

aio_psql_admin() {
  _port="${PGPORT:-$AIO_PG_PORT}"
  _args=""
  if [ -n "${AIO_PG_ADMIN_SOCKET:-}" ]; then
    _args="-h ${AIO_PG_ADMIN_SOCKET} -p ${_port}"
  elif [ -n "${AIO_PG_USE_HOST:-}" ]; then
    _args="-h 127.0.0.1 -p ${_port}"
  elif [ -n "${PGDATA:-}" ]; then
    _args="-h ${PGDATA} -p ${_port}"
  fi
  # shellcheck disable=SC2086
  aio_as_postgres psql $_args -v ON_ERROR_STOP=1 postgres "$@"
}

aio_pg_isready() {
  _port="${PGPORT:-$AIO_PG_PORT}"
  aio_as_postgres pg_isready -h 127.0.0.1 -p "$_port" -q
}

aio_secret_write() {
  _file="$1"
  _value="$2"
  umask 077
  printf '%s' "$_value" > "$_file"
  if id postgres >/dev/null 2>&1; then
    chown postgres:postgres "$_file" 2>/dev/null || true
  fi
  chmod 600 "$_file"
}

aio_secret_read() {
  tr -d '\n' < "$1"
}

aio_pg_hba_harden() {
  _hba="$PGDATA/pg_hba.conf"
  if grep -q "$AIO_PG_AUTH_MARKER" "$_hba" 2>/dev/null; then
    return 1
  fi
  _tmp="$(mktemp)"
  cat > "$_tmp" <<EOF
# $AIO_PG_AUTH_MARKER — managed by flutics-aio; do not edit
local   all             all                                     peer
host    all             all             127.0.0.1/32            scram-sha-256
host    all             all             ::1/128                 scram-sha-256
EOF
  if id postgres >/dev/null 2>&1; then
    chown postgres:postgres "$_tmp" 2>/dev/null || true
  fi
  chmod 600 "$_tmp"
  mv "$_tmp" "$_hba"
  return 0
}

# Run while Postgres is up (local peer). Idempotent.
aio_pg_ensure_auth() {
  _flutics_pw="$1"
  _backup_pw_file="$PGDATA/.backup_pw"
  _postgres_pw_file="$PGDATA/.postgres_pw"

  if [ ! -f "$_backup_pw_file" ]; then
    aio_secret_write "$_backup_pw_file" "$(rand_hex 16)"
  fi
  if [ ! -f "$_postgres_pw_file" ]; then
    aio_secret_write "$_postgres_pw_file" "$(rand_hex 16)"
  fi
  _backup_pw="$(aio_secret_read "$_backup_pw_file")"
  _postgres_pw="$(aio_secret_read "$_postgres_pw_file")"

  _super="$(aio_psql_admin -Atqc "SELECT current_user")"
  aio_psql_admin <<EOSQL
ALTER ROLE ${_super} PASSWORD '${_postgres_pw}';
ALTER ROLE flutics PASSWORD '${_flutics_pw}';
DO \$\$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '${AIO_BACKUP_ROLE}') THEN
    CREATE ROLE ${AIO_BACKUP_ROLE} LOGIN BYPASSRLS PASSWORD '${_backup_pw}';
  END IF;
END
\$\$;
ALTER ROLE ${AIO_BACKUP_ROLE} PASSWORD '${_backup_pw}';
GRANT pg_read_all_data TO ${AIO_BACKUP_ROLE};
GRANT CONNECT ON DATABASE flutics TO ${AIO_BACKUP_ROLE};
EOSQL

  if aio_pg_hba_harden; then
    aio_as_postgres pg_ctl -D "$PGDATA" reload
  fi
}
