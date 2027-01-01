#!/usr/bin/env bash
# Native shared-cell benchmark (no Docker). Usage: run-native.sh [RT_CONNECTIONS ...]
# Example: run-native.sh 0 0 100 200
set -euo pipefail
if [ "$#" -lt 1 ]; then
  echo "usage: run-native.sh <rt0> [rt1 ...]" >&2
  exit 2
fi
RTS=("$@")

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
REPO="$(cd "$ROOT/.." && pwd)"
RUN_DIR="${LOADTEST_RUN_DIR:-$(mktemp -d)}"
mkdir -p "$RUN_DIR"
LOG="$RUN_DIR/run.log"
exec > >(tee -a "$LOG") 2>&1

PG_BIN="${PG_BIN:-}"
if [ -z "$PG_BIN" ]; then
  for d in "$HOME/.local/share/mise/installs/postgres/"*/bin; do
    [ -x "$d/pg_ctl" ] && PG_BIN=$d && break
  done
fi
[ -n "$PG_BIN" ] && [ -x "$PG_BIN/pg_ctl" ] || { echo "run-native: set PG_BIN to postgres bin dir" >&2; exit 1; }

WEB="${FLUTICS_WEB_DIR:-$REPO/web/dist}"
TOOLCHAIN="${FLUTICS_TOOLCHAIN_DIR:-$REPO/web/dist-toolchain}"
[ -f "$WEB/index.html" ] || { echo "run-native: build web (missing $WEB/index.html)" >&2; exit 1; }

SRV_BIN="${FLUTICS_SERVER_BIN:-$RUN_DIR/flutics-server}"
if [ ! -x "$SRV_BIN" ]; then
  echo "== build server"
  (cd "$REPO" && go build -o "$SRV_BIN" ./cmd/flutics-server)
fi

K6_BIN="${K6_BIN:-k6}"
command -v "$K6_BIN" >/dev/null || { echo "run-native: k6 not found (install or set K6_BIN)" >&2; exit 1; }

APPS_ROOT="${FLUTICS_APPS_DIR:-}"
[ -n "$APPS_ROOT" ] || { echo "run-native: set FLUTICS_APPS_DIR" >&2; exit 1; }

SRV_PID=
PG_STARTED=
rt_pid=
PG_SU="$(id -un)"
fp() { python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])'; }
DBP=$(fp)
API=$(fp)
CONTENT=$(fp)
MEM_CAP_MODE=GOMEMLIMIT
MEM_CAP_VALUE=1500MiB
echo "== memory cap: $MEM_CAP_MODE=$MEM_CAP_VALUE (soft limit, no cgroup)"

cleanup() {
  local st=$?
  [ -z "$rt_pid" ] || kill "$rt_pid" 2>/dev/null || true
  [ -z "$SRV_PID" ] || kill "$SRV_PID" 2>/dev/null || true
  [ -z "$PG_STARTED" ] || "$PG_BIN/pg_ctl" -D "$RUN_DIR/pg" -m immediate stop >/dev/null 2>&1 || true
  exit "$st"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

echo "== run dir $RUN_DIR"
[ ! -e "$RUN_DIR/pg" ] || { echo "run-native: $RUN_DIR/pg exists; use a new LOADTEST_RUN_DIR" >&2; exit 1; }
"$ROOT/scripts/gen-env.sh" >/dev/null
# shellcheck disable=SC1090
source "$ROOT/.env.generated"

"$PG_BIN/initdb" -D "$RUN_DIR/pg" --auth=trust -U "$PG_SU" >/dev/null
"$PG_BIN/pg_ctl" -D "$RUN_DIR/pg" -o "-p $DBP -c unix_socket_directories='' -c listen_addresses=127.0.0.1" -l "$RUN_DIR/pg.log" -w start >/dev/null
PG_STARTED=1
"$PG_BIN/psql" -h 127.0.0.1 -p "$DBP" -U "$PG_SU" -d postgres -v ON_ERROR_STOP=1 <<'EOSQL'
CREATE ROLE flutics LOGIN CREATEROLE PASSWORD 'flutics';
CREATE DATABASE flutics OWNER flutics;
EOSQL
DB_URL="postgres://flutics:flutics@127.0.0.1:$DBP/flutics?sslmode=disable"
PROV_URL="postgres://$PG_SU@127.0.0.1:$DBP/flutics?sslmode=disable"
PSQL_Q="$PG_BIN/psql -h 127.0.0.1 -p $DBP -U flutics flutics"

export FLUTICS_ADDR="127.0.0.1:$API"
export FLUTICS_PUBLIC_URL="http://cells.test:$API"
export FLUTICS_CONTENT_ADDR="127.0.0.1:$CONTENT"
export FLUTICS_CONTENT_URL="http://content.test:$CONTENT"
export FLUTICS_DATABASE_URL="$DB_URL"
export FLUTICS_DATA_DIR="$RUN_DIR/data"
export FLUTICS_SEED=false
export FLUTICS_WEB_DIR="$WEB"
export FLUTICS_TOOLCHAIN_DIR="$TOOLCHAIN"
export FLUTICS_INSECURE_COOKIES=true
export FLUTICS_DISABLE_RATE_LIMIT=1
export FLUTICS_TELEMETRY=off
export FLUTICS_CELL_MODE=true
export FLUTICS_CELL_ID=loadtest-native
export FLUTICS_CELL_BASE_DOMAIN=cells.test
export FLUTICS_CONTENT_BASE_DOMAIN=content.test
export FLUTICS_CELL_MASTER_KEY
export FLUTICS_CELL_ADMIN_TOKEN_SHA256
export FLUTICS_SECRET
export FLUTICS_MARKETPLACE_URL=http://127.0.0.1:19999
export MCP_SERVER_ENABLED=true
export GOMEMLIMIT="$MEM_CAP_VALUE"

export LOADTEST_HTTP_PROXY="http://127.0.0.1:$API"

CPUSET="${FLUTICS_CPUSET:-0,1}"
echo "== start server (cpus $CPUSET)"
taskset -c "$CPUSET" "$SRV_BIN" >"$RUN_DIR/srv.log" 2>&1 &
SRV_PID=$!

for _ in $(seq 90); do
  kill -0 "$SRV_PID" 2>/dev/null || { echo "run-native: server exited" >&2; tail -n 30 "$RUN_DIR/srv.log" >&2; exit 1; }
  curl -sf -m2 "http://127.0.0.1:$API/healthz" >/dev/null && break
  sleep 1
done
curl -sf -m5 "http://127.0.0.1:$API/healthz" >/dev/null

umask 077
LOADTEST_PASSWORD="lt-native-$RANDOM$RANDOM"
printf '%s' "$LOADTEST_PASSWORD" >"$RUN_DIR/password"
export LOADTEST_PASSWORD

echo "== provision"
export FLUTICS_APPS_DIR="$APPS_ROOT"
export FLUTICS_API_PORT="$API"
LOADTEST_NATIVE=1 LOADTEST_DATABASE_URL="$PROV_URL" \
  HTTP_PROXY="$LOADTEST_HTTP_PROXY" http_proxy="$LOADTEST_HTTP_PROXY" \
  HTTPS_PROXY="$LOADTEST_HTTP_PROXY" https_proxy="$LOADTEST_HTTP_PROXY" \
  NODE_USE_ENV_PROXY=1 \
  "$ROOT/scripts/provision.sh"

server_alive() {
  kill -0 "$SRV_PID" 2>/dev/null && curl -sf -m2 "http://127.0.0.1:$API/healthz" >/dev/null
}

print_diag() {
  local label=$1
  if ! server_alive; then
    echo "== $label: server not running"
    exit 1
  fi
  local rss fds pool
  rss=$(awk '/VmRSS/ {print $2; exit}' "/proc/$SRV_PID/status" 2>/dev/null || echo 0)
  fds=$(ls "/proc/$SRV_PID/fd" 2>/dev/null | wc -l)
  pool=$($PSQL_Q -tA -c "select count(*) from pg_stat_activity where datname='flutics';")
  echo "== $label diag rss_kb=$rss open_fds=$fds db_backends=$pool load=$(uptime | sed -n 's/.*load average: //p')"
}

prove_streams() {
  echo "== prove 10 streams on org1-user1 after release"
  RT_ONE_USER=org1-user1@load.test RT_CONNECTIONS=10 RT_SECONDS=8 RT_RAMP_SECONDS=0 \
    FLUTICS_PORT="$API" FLUTICS_PUBLIC_URL="http://cells.test:$API" \
    LOADTEST_PASSWORD="$LOADTEST_PASSWORD" \
    node "$ROOT/scripts/realtime-clients.mjs"
}

run_mix() {
  local rt=$1 tag=$2
  local out="$RUN_DIR/k6-${tag}.json"
  local sum="$RUN_DIR/k6-${tag}-summary.txt"
  local analysis="$RUN_DIR/k6-${tag}-analysis.txt"
  local rtlog="$RUN_DIR/rt-${tag}.log"

  echo "======== RT=$rt tag=$tag ========"
  if ! server_alive; then
    echo "run-native: server dead before RT=$rt"
    exit 1
  fi

  if [ "$rt" != 0 ]; then
    RT_SECONDS=55 RT_RAMP_SECONDS=10 RT_CONNECTIONS="$rt" \
      FLUTICS_PORT="$API" FLUTICS_PUBLIC_URL="http://cells.test:$API" \
      LOADTEST_PASSWORD="$LOADTEST_PASSWORD" \
      node "$ROOT/scripts/realtime-clients.mjs" >"$rtlog" 2>&1 &
    rt_pid=$!
    sleep 3
  fi

  HTTP_PROXY="$LOADTEST_HTTP_PROXY" http_proxy="$LOADTEST_HTTP_PROXY" \
    HTTPS_PROXY="$LOADTEST_HTTP_PROXY" https_proxy="$LOADTEST_HTTP_PROXY" \
    NO_PROXY="jslib.k6.io,127.0.0.1,localhost" no_proxy="jslib.k6.io,127.0.0.1,localhost" \
    "$K6_BIN" run --summary-trend-stats="avg,p(50),p(95),max" \
    -e K6_PROFILE=minute -e K6_VUS=25 -e K6_DURATION=60s \
    -e LOADTEST_PASSWORD="$LOADTEST_PASSWORD" \
    -e FLUTICS_PORT="$API" \
    -e FLUTICS_PUBLIC_URL="http://cells.test:$API" \
    --out "json=$out" \
    "$ROOT/k6/scenario.js" | tee "$sum"

  if [ -n "$rt_pid" ]; then
    wait "$rt_pid"
    rt_pid=
  fi

  if ! server_alive; then
    echo "run-native: server died during RT=$rt"
    exit 1
  fi

  WARMUP_SEC=15 node "$ROOT/scripts/analyze-k6.mjs" "$out" | tee "$analysis"

  if [ "$rt" != 0 ]; then
    sleep 15
    print_diag "post-RT-$rt"
    prove_streams
  else
    print_diag "post-RT-0"
  fi
  if [ "$rt" != 0 ]; then
    echo "== artifacts: $out $sum $analysis $rtlog"
  else
    echo "== artifacts: $out $sum $analysis"
  fi
}

idx=0
for rt in "${RTS[@]}"; do
  idx=$((idx + 1))
  run_mix "$rt" "run${idx}-rt${rt}"
done

echo "== done log=$LOG run_dir=$RUN_DIR"
