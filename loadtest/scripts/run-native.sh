#!/usr/bin/env bash
# Native shared-cell benchmark (no Docker). Usage: run-native.sh [RT_CONNECTIONS ...]
# Example: run-native.sh 0 0 100 200
# Soak: SOAK_MINUTES=65 run-native.sh 100  (one steady mix, build tag loadtest, no per-request k6 JSON)
set -euo pipefail
SOAK_MINUTES="${SOAK_MINUTES:-}"
SOAK_MODE=0
if [ -n "$SOAK_MINUTES" ]; then
  case "$SOAK_MINUTES" in
    *[!0-9]*|'') echo "run-native: SOAK_MINUTES must be a positive integer" >&2; exit 2 ;;
    0*) echo "run-native: SOAK_MINUTES must not have a leading zero" >&2; exit 2 ;;
  esac
  [ "$SOAK_MINUTES" -gt 0 ] || { echo "run-native: SOAK_MINUTES must be > 0" >&2; exit 2; }
  [ "$#" -eq 1 ] || { echo "usage: SOAK_MINUTES=N run-native.sh <rt_connections>" >&2; exit 2; }
  SOAK_MODE=1
  RTS=("$1")
elif [ "$#" -lt 1 ]; then
  echo "usage: run-native.sh <rt0> [rt1 ...]" >&2
  exit 2
else
  RTS=("$@")
fi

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
if [ ! -x "$SRV_BIN" ] || [ "$SOAK_MODE" -eq 1 ]; then
  echo "== build server"
  build_tags=()
  [ "$SOAK_MODE" -eq 1 ] && build_tags=(-tags loadtest)
  (cd "$REPO" && go build "${build_tags[@]}" -o "$SRV_BIN" ./cmd/flutics-server)
fi

K6_BIN="${K6_BIN:-k6}"
command -v "$K6_BIN" >/dev/null || { echo "run-native: k6 not found (install or set K6_BIN)" >&2; exit 1; }

APPS_ROOT="${FLUTICS_APPS_DIR:-}"
[ -n "$APPS_ROOT" ] || { echo "run-native: set FLUTICS_APPS_DIR" >&2; exit 1; }

SRV_PID=
PG_STARTED=
rt_pid=
k6_pid=
monitor_pid=
PPROF=
SOAK_START=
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
  [ -z "$monitor_pid" ] || kill "$monitor_pid" 2>/dev/null || true
  [ -z "$k6_pid" ] || kill "$k6_pid" 2>/dev/null || true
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

if [ "$SOAK_MODE" -eq 1 ]; then
  PPROF=$(fp)
  export FLUTICS_LOADTEST_PPROF="127.0.0.1:$PPROF"
  echo "== loadtest pprof on 127.0.0.1:$PPROF"
fi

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

soak_take_heap() {
  local name=$1
  curl -sf -m30 "http://127.0.0.1:$PPROF/debug/pprof/heap?gc=1" -o "$RUN_DIR/heap-${name}.pb.gz"
}

soak_csv_line() {
  local elapsed=$1
  local rss="" rssanon="" fds="" pool="" heap_in="" heap_live="" gor=""
  if [ -r "/proc/$SRV_PID/status" ]; then
    rss=$(awk '/VmRSS/ {print $2; exit}' "/proc/$SRV_PID/status" 2>/dev/null || true)
    rssanon=$(awk '/RssAnon/ {print $2; exit}' "/proc/$SRV_PID/status" 2>/dev/null || true)
  fi
  if [ -d "/proc/$SRV_PID/fd" ]; then
    fds=$(ls "/proc/$SRV_PID/fd" 2>/dev/null | wc -l || true)
  fi
  pool=$($PSQL_Q -tA -c "select count(*) from pg_stat_activity where datname='flutics';" 2>/dev/null || true)
  local stats heap_fields
  stats=$(curl -sf -m3 "http://127.0.0.1:$PPROF/loadtest/stats" 2>/dev/null || true)
  heap_fields=$(printf '%s' "$stats" | python3 -c 'import json,sys
s=sys.stdin.read().strip()
if s:
  try:
    d=json.loads(s)
    print(d.get("heap_inuse",""), d.get("heap_live_gc",""), d.get("goroutines",""), sep="\t")
  except (json.JSONDecodeError,TypeError,ValueError):
    pass
' 2>/dev/null || true)
  if [ -n "$heap_fields" ]; then
    IFS=$'\t' read -r heap_in heap_live gor <<<"$heap_fields"
  fi
  {
    printf '%s' "$elapsed"
    for v in "$rss" "$rssanon" "$heap_in" "$heap_live" "$gor" "$fds" "$pool"; do
      printf ',%s' "${v:-}"
    done
    printf '\n'
  } >>"$RUN_DIR/soak.csv"
}

soak_monitor() {
  while kill -0 "$SRV_PID" 2>/dev/null; do
    sleep 60
    [ -n "${SOAK_START:-}" ] || continue
    soak_csv_line "$((SECONDS - SOAK_START))" || true
  done
}

# Waits until $SECONDS reaches $1; fails at once when a part of the test has stopped.
soak_wait_until() {
  local gone=
  while [ "$SECONDS" -lt "$1" ]; do
    sleep 5
    if ! kill -0 "$SRV_PID" 2>/dev/null; then gone="server"
    elif ! kill -0 "$k6_pid" 2>/dev/null; then gone="k6"
    elif [ -n "$rt_pid" ] && ! kill -0 "$rt_pid" 2>/dev/null; then gone="realtime clients"
    fi
    if [ -n "$gone" ]; then
      echo "run-native: $gone stopped, ending the soak early" >&2
      return 1
    fi
  done
}

soak_rt_summary_bad() {
  local log=$1 line refused dropped
  [ -f "$log" ] || return 1
  line=$(grep -E 'opened=.*refused=.*dropped_early=' "$log" | tail -1 || true)
  [ -n "$line" ] || return 1
  refused=$(printf '%s' "$line" | sed -n 's/.*refused=\([^ ]*\).*/\1/p')
  dropped=$(printf '%s' "$line" | sed -n 's/.*dropped_early=\([0-9]*\).*/\1/p')
  [ "${dropped:-0}" != 0 ] && return 0
  [ -n "$refused" ] && [ "$refused" != "0" ] && return 0
  return 1
}

run_soak() {
  local rt=$1
  local soak_sec=$((SOAK_MINUTES * 60))
  local warmup_sec=300
  if [ "$SOAK_MINUTES" -lt 50 ]; then
    warmup_sec=$((soak_sec / 10))
    [ "$warmup_sec" -gt 0 ] || warmup_sec=15
  fi
  local dur="${soak_sec}s"
  local sum="$RUN_DIR/k6-soak-summary.txt"
  local rtlog="$RUN_DIR/rt-soak.log"

  echo "======== soak RT=$rt minutes=$SOAK_MINUTES warmup_sec=$warmup_sec ========"
  if ! server_alive; then
    echo "run-native: server dead before soak"
    exit 1
  fi

  echo "seconds,vmrss_kb,rssanon_kb,heap_inuse_bytes,heap_live_gc_bytes,goroutines,open_fds,db_backends" >"$RUN_DIR/soak.csv"
  rm -f "$RUN_DIR/heap-warmup.pb.gz" "$RUN_DIR/heap-end.pb.gz"

  if [ "$rt" != 0 ]; then
    RT_SECONDS="$soak_sec" RT_RAMP_SECONDS=10 RT_TOKEN_REFRESH_SEC=240 RT_CONNECTIONS="$rt" \
      FLUTICS_PORT="$API" FLUTICS_PUBLIC_URL="http://cells.test:$API" \
      LOADTEST_PASSWORD="$LOADTEST_PASSWORD" \
      node "$ROOT/scripts/realtime-clients.mjs" >"$rtlog" 2>&1 &
    rt_pid=$!
    sleep 3
  fi

  SOAK_START=$SECONDS
  soak_monitor &
  monitor_pid=$!

  HTTP_PROXY="$LOADTEST_HTTP_PROXY" http_proxy="$LOADTEST_HTTP_PROXY" \
    HTTPS_PROXY="$LOADTEST_HTTP_PROXY" https_proxy="$LOADTEST_HTTP_PROXY" \
    NO_PROXY="jslib.k6.io,127.0.0.1,localhost" no_proxy="jslib.k6.io,127.0.0.1,localhost" \
    "$K6_BIN" run --summary-trend-stats="avg,p(50),p(95),max" \
    -e K6_PROFILE=minute -e K6_VUS=25 -e K6_DURATION="$dur" \
    -e LOADTEST_PASSWORD="$LOADTEST_PASSWORD" \
    -e FLUTICS_PORT="$API" \
    -e FLUTICS_PUBLIC_URL="http://cells.test:$API" \
    "$ROOT/k6/scenario.js" >"$sum" 2>&1 &
  k6_pid=$!

  local soak_early=0
  soak_wait_until "$((SOAK_START + warmup_sec))" || soak_early=1
  if [ "$soak_early" -eq 0 ]; then
    echo "== soak heap profile (warmup, load running)"
    soak_take_heap warmup || true
    soak_wait_until "$((SOAK_START + soak_sec - 20))" || soak_early=1
  fi
  echo "== soak heap profile (end)"
  soak_take_heap end || true
  if [ "$soak_early" -ne 0 ]; then
    kill "$k6_pid" $rt_pid 2>/dev/null || true
  fi

  local k6_st=0 rt_st=0 exit_st=0
  set +e
  wait "$k6_pid"
  k6_st=$?
  k6_pid=
  if [ -n "${rt_pid:-}" ]; then
    wait "$rt_pid" || rt_st=$?
    rt_pid=
  fi
  kill "$monitor_pid" 2>/dev/null || true
  monitor_pid=
  soak_csv_line "$((SECONDS - SOAK_START))" || true

  echo "== heap pprof top diff (end vs warmup)"
  go tool pprof -top -diff_base="$RUN_DIR/heap-warmup.pb.gz" "$RUN_DIR/heap-end.pb.gz" \
    >"$RUN_DIR/heap-diff-top.txt" 2>&1 || true
  cat "$RUN_DIR/heap-diff-top.txt"
  if [ "$soak_early" -eq 0 ] && { [ ! -s "$RUN_DIR/heap-warmup.pb.gz" ] || [ ! -s "$RUN_DIR/heap-end.pb.gz" ]; }; then
    echo "run-native: a heap profile is missing" >&2
    exit_st=1
  fi

  if server_alive; then
    print_diag "post-soak"
  else
    echo "== post-soak: server not running"
  fi
  if [ -f "$rtlog" ]; then
    sed -n '/== realtime clients summary ==/,$p' "$rtlog" || true
  fi
  echo "== soak artifacts: $RUN_DIR/soak.csv $sum $rtlog heap-*.pb.gz heap-diff-top.txt"

  [ "$soak_early" -ne 0 ] && exit_st=1
  [ "$k6_st" -ne 0 ] && exit_st=1
  [ "$rt_st" -ne 0 ] && exit_st=1
  if [ "$rt" != 0 ] && soak_rt_summary_bad "$rtlog"; then
    echo "run-native: realtime summary shows refused or dropped_early streams" >&2
    exit_st=1
  fi
  set -e
  [ "$exit_st" -eq 0 ] || exit "$exit_st"
}

if [ "$SOAK_MODE" -eq 1 ]; then
  run_soak "${RTS[0]}"
else
  idx=0
  for rt in "${RTS[@]}"; do
    idx=$((idx + 1))
    run_mix "$rt" "run${idx}-rt${rt}"
  done
fi

echo "== done log=$LOG run_dir=$RUN_DIR"
