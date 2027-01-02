#!/usr/bin/env bash
# Runs one load-test size. Usage: run-benchmark.sh small|large [--no-provision]
set -euo pipefail
SIZE=${1:?usage: run-benchmark.sh small|large [--no-provision]}
NOPROV=0
if [ "${2:-}" = --no-provision ]; then NOPROV=1; fi
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
[ -f "$ROOT/compose.$SIZE.yml" ] || { echo "run-benchmark: unknown size $SIZE" >&2; exit 2; }
OUT="$ROOT/results-${SIZE}.json"
SUMMARY="$ROOT/results-${SIZE}-summary.txt"
ENV_FILE="$ROOT/.env.generated"
if docker info >/dev/null 2>&1; then
  DOCKER=(docker)
else
  DOCKER=(sudo docker)
fi
COMPOSE=("${DOCKER[@]}" compose -f "$ROOT/docker-compose.yml" -f "$ROOT/compose.${SIZE}.yml" --env-file "$ENV_FILE")

if [ ! -f "$ENV_FILE" ]; then
  "$ROOT/scripts/gen-env.sh" >/dev/null
fi

echo "== size $SIZE (postgres limits: cpus=1 mem=1536m; see docker-compose.yml)"

if [ "$NOPROV" = 0 ]; then
  "${COMPOSE[@]}" down -v >/dev/null 2>&1 || true
fi

if [ "$NOPROV" = 1 ] && ! [ -f "$ROOT/.loadtest-password" ] && [ -z "${LOADTEST_PASSWORD:-}" ]; then
  echo "run-benchmark: nothing provisioned yet, run without --no-provision first" >&2; exit 1
fi
"${COMPOSE[@]}" up -d --build --wait

"$ROOT/scripts/hosts.sh"

for _ in $(seq 120); do
  curl -sf -m2 "http://127.0.0.1:8080/healthz" >/dev/null && break
  sleep 2
done

if [ "$NOPROV" = 0 ]; then
  "$ROOT/scripts/provision.sh" | tee "$ROOT/provision.log"
  # provision.sh EXIT trap recreates api without compose.$SIZE.yml; force limits back.
  "${COMPOSE[@]}" up -d --force-recreate --wait api
fi
CAP=$("${DOCKER[@]}" inspect -f '{{.HostConfig.Memory}} {{.HostConfig.NanoCpus}}' "$("${COMPOSE[@]}" ps -q api)")
[ "${CAP%% *}" -gt 0 ] && [ "${CAP##* }" -gt 0 ] || { echo "run-benchmark: the API has no memory or CPU limit ($CAP)" >&2; exit 1; }
echo "== API limits: bytes and nano-CPUs $CAP"

STATS_LOG="$ROOT/stats-${SIZE}.log"
: >"$STATS_LOG"
(
  while true; do
    date -u +%Y-%m-%dT%H:%M:%SZ
    "${DOCKER[@]}" stats --no-stream --format '{{.Name}} {{.CPUPerc}} {{.MemUsage}}' 2>/dev/null || true
    sleep 5
  done
) >>"$STATS_LOG" &
STATS_PID=$!
trap 'kill $STATS_PID 2>/dev/null || true' EXIT

RT_CONNECTIONS=${RT_CONNECTIONS:-0}
RT_PID=
RT_LOG="$ROOT/realtime-${SIZE}.log"
if [ "$RT_CONNECTIONS" != 0 ]; then
  echo "== realtime clients (RT_CONNECTIONS=$RT_CONNECTIONS)"
  : >"$RT_LOG"
  RT_SECONDS=${RT_SECONDS:-540}
  rt_extra=()
  [ "$RT_SECONDS" -gt 240 ] && rt_extra=(RT_TOKEN_REFRESH_SEC=240)
  LOADTEST_PASSWORD="$("$ROOT/scripts/load-password.sh")" \
    RT_CONNECTIONS="$RT_CONNECTIONS" RT_SECONDS="$RT_SECONDS" "${rt_extra[@]}" \
    FLUTICS_PORT=8080 FLUTICS_PUBLIC_URL="${FLUTICS_PUBLIC_URL:-http://cells.test:8080}" \
    node "$ROOT/scripts/realtime-clients.mjs" >>"$RT_LOG" 2>&1 &
  RT_PID=$!
fi

echo "== k6"
K6=0
k6 run --summary-trend-stats="avg,p(50),p(95),p(99),max" \
  -e LOADTEST_PASSWORD="$("$ROOT/scripts/load-password.sh")" \
  -e FLUTICS_PORT=8080 \
  --out "json=$OUT" \
  "$ROOT/k6/scenario.js" | tee "$SUMMARY" || K6=$?   # the ramp goes past the thresholds on purpose

if [ -n "$RT_PID" ]; then
  RT=0
  wait "$RT_PID" || RT=$?
  echo "== realtime log tail"
  tail -20 "$RT_LOG" || true
  [ "$RT" = 0 ] || { echo "realtime clients failed (exit $RT), see $RT_LOG" >&2; [ "$K6" != 0 ] || K6=$RT; }
fi

node "$ROOT/scripts/analyze-k6.mjs" "$OUT" | tee "$ROOT/results-${SIZE}-analysis.txt" || true

kill $STATS_PID 2>/dev/null || true

API_CID=$("${COMPOSE[@]}" ps -q api)
API_OOM=$("${DOCKER[@]}" inspect -f '{{.State.OOMKilled}} {{.State.ExitCode}} {{.State.Status}}' "$API_CID")
echo "== API after run: $API_OOM (want oom=false exit=0 status=running)"

echo "== pool snapshot"
"${COMPOSE[@]}" exec -T db psql -U flutics -d flutics -c \
  "select state, count(*) from pg_stat_activity where datname='flutics' group by 1 order by 1;" \
  | tee "$ROOT/pg-pool-${SIZE}.txt"
exit "$K6"
