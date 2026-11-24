#!/bin/sh
# Exercise the real flutics-aio entrypoint (fresh + legacy data dirs).
set -eu

MODE="${1:?mode}"
DATA_ROOT="${2:?data root}"
ROOT="$(cd "$(dirname "$0")" && pwd)"
export AIO_PG_PORT="${FLUTICS_AIO_PG_PORT:-55432}"
export PGPORT="$AIO_PG_PORT"
FLUTICS_SERVER="${FLUTICS_SERVER_BIN:?FLUTICS_SERVER_BIN}"
FLUTICS_WEB_DIR="${FLUTICS_WEB_DIR:?FLUTICS_WEB_DIR}"

ensure_pg_tools() {
  for ver in 17 16 15; do
    _dir="/usr/lib/postgresql/${ver}/bin"
    if [ -x "$_dir/initdb" ]; then
      export PATH="$_dir:$PATH"
      return 0
    fi
  done
  return 1
}

ensure_pg_tools || exit 1

if ! id postgres >/dev/null 2>&1; then
  echo "postgres OS user required" >&2
  exit 1
fi
if ! id flutics >/dev/null 2>&1; then
  useradd -r -M -s /bin/sh flutics 2>/dev/null || adduser -D -H flutics 2>/dev/null || {
    echo "flutics OS user required" >&2
    exit 1
  }
fi

WRAP="/var/tmp/flutics-aio-wrap-$$"
rm -rf "$WRAP"
mkdir -p "$WRAP"
chmod 755 "$WRAP"
cat > "$WRAP/su-exec" <<'EOF'
#!/bin/sh
user="$1"
shift
if command -v runuser >/dev/null 2>&1; then
  exec runuser -u "$user" -- "$@"
fi
if command -v su-exec >/dev/null 2>&1; then
  exec su-exec "$user" "$@"
fi
echo "su-exec shim: no runuser/su-exec" >&2
exit 1
EOF
chmod 755 "$WRAP/su-exec"
cat > "$WRAP/flutics-server" <<EOF
#!/bin/sh
exec "$FLUTICS_SERVER" "\$@"
EOF
chmod 755 "$WRAP/flutics-server"
export PATH="$WRAP:$PATH"

rand_hex() {
  od -An -N"$1" -tx1 /dev/urandom | tr -d ' \n'
}

hba_no_trust() {
  ! grep -E '[[:space:]]trust[[:space:]]*$' "$DATA_ROOT/postgres/pg_hba.conf" 2>/dev/null
}

wait_healthz() {
  for _ in $(seq 1 120); do
    if ! kill -0 "$EP_PID" 2>/dev/null; then
      echo "entrypoint exited before /healthz" >&2
      return 1
    fi
    if curl -sf "http://127.0.0.1:${FLUTICS_TEST_PORT:-8080}/healthz" >/dev/null 2>&1; then
      return 0
    fi
    sleep 1
  done
  return 1
}

run_entrypoint() {
  FLUTICS_AIO_DATA_DIR="$DATA_ROOT" \
  FLUTICS_AIO_DEPLOY_DIR="$ROOT" \
  FLUTICS_PUBLIC_URL="${FLUTICS_PUBLIC_URL:-https://aio-test.example}" \
  FLUTICS_CONTENT_URL="${FLUTICS_CONTENT_URL:-https://apps.aio-test.example.net}" \
  FLUTICS_BOOTSTRAP_ADMIN_EMAIL="${FLUTICS_BOOTSTRAP_ADMIN_EMAIL:-admin@aio-test.example}" \
  FLUTICS_BOOTSTRAP_ADMIN_PASSWORD="${FLUTICS_BOOTSTRAP_ADMIN_PASSWORD:-test-bootstrap-pass}" \
  FLUTICS_WEB_DIR="$FLUTICS_WEB_DIR" \
  FLUTICS_TOOLCHAIN_DIR="${FLUTICS_TOOLCHAIN_DIR:-$FLUTICS_WEB_DIR}" \
  FLUTICS_ADDR=":${FLUTICS_TEST_PORT:-8080}" \
  FLUTICS_CONTENT_ADDR=":${FLUTICS_TEST_CONTENT_PORT:-8081}" \
  FLUTICS_TELEMETRY=off \
  PATH="$WRAP:$(dirname "$FLUTICS_SERVER"):$PATH" \
  sh "$ROOT/entrypoint.sh" &
  EP_PID=$!
  if ! wait_healthz; then
    kill "$EP_PID" 2>/dev/null || true
    wait "$EP_PID" 2>/dev/null || true
    echo "entrypoint did not reach /healthz" >&2
    exit 2
  fi
}

stop_entrypoint() {
  if [ -n "${EP_PID:-}" ] && kill -0 "$EP_PID" 2>/dev/null; then
    kill -TERM "$EP_PID" 2>/dev/null || true
    wait "$EP_PID" 2>/dev/null || true
  fi
  sleep 2
}

case "$MODE" in
  fresh)
    rm -rf "$DATA_ROOT"
    mkdir -p "$DATA_ROOT"
    chmod 755 "$DATA_ROOT"
    run_entrypoint
    hba_no_trust || exit 3
    [ -f "$DATA_ROOT/postgres/.backup_pw" ] || exit 4
    stop_entrypoint
    run_entrypoint
    wait_healthz || exit 5
    stop_entrypoint
    ;;
  legacy)
    rm -rf "$DATA_ROOT"
    mkdir -p "$DATA_ROOT/postgres" "$DATA_ROOT/flutics" "$DATA_ROOT/secret"
    chmod 755 "$DATA_ROOT"
    chown -R postgres:postgres "$DATA_ROOT/postgres"
    chown flutics:flutics "$DATA_ROOT/flutics"
    PGDATA="$DATA_ROOT/postgres"
    runuser -u postgres -- initdb -D "$PGDATA" --encoding=UTF8 --locale=C
    {
      echo "listen_addresses = '127.0.0.1'"
      echo "unix_socket_directories = '$PGDATA'"
      echo "port = $AIO_PG_PORT"
    } >> "$PGDATA/postgresql.conf"
    {
      echo '# flutics-aio-postgres-backup: local superuser for pg_dump'
      echo 'host all postgres 127.0.0.1/32 trust'
    } >> "$PGDATA/pg_hba.conf"
    runuser -u postgres -- pg_ctl -D "$PGDATA" -w -l "$PGDATA/server.log" start
    _flutics_pw="$(rand_hex 16)"
    printf '%s' "$_flutics_pw" > "$PGDATA/.flutics_pw"
    chmod 600 "$PGDATA/.flutics_pw"
    chown postgres:postgres "$PGDATA/.flutics_pw"
    runuser -u postgres -- psql -h "$PGDATA" -p "$AIO_PG_PORT" -v ON_ERROR_STOP=1 postgres <<EOSQL
CREATE ROLE flutics WITH LOGIN PASSWORD '${_flutics_pw}' CREATEROLE;
CREATE DATABASE flutics OWNER flutics;
EOSQL
    runuser -u postgres -- pg_ctl -D "$PGDATA" -m fast -w stop
    chown -R postgres:postgres "$PGDATA" 2>/dev/null || true
    mkdir -p "$DATA_ROOT/flutics" "$DATA_ROOT/secret"
    chown flutics:flutics "$DATA_ROOT/flutics" 2>/dev/null || true
    run_entrypoint
    hba_no_trust || exit 3
    [ -f "$PGDATA/.backup_pw" ] || exit 4
    stop_entrypoint
    run_entrypoint
    wait_healthz || exit 5
    stop_entrypoint
    ;;
  *)
    echo "usage: $0 fresh|legacy <data-root>" >&2
    exit 1
    ;;
esac
