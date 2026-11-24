#!/usr/bin/env bash
# Runs two flutics-server instances against one fresh Postgres database (and,
# with REDIS_URL set, one Redis) plus a local flutics-cloud collector, then
# checks that state is shared: migrations race, sign-in and app rate limits,
# events processed once, a settings change seen by both, telemetry sent once,
# MCP answered by either instance, graceful shutdown.
#
#   scripts/multi-instance-demo.sh                      # Postgres only
#   REDIS_URL=redis://127.0.0.1:6379/2 scripts/multi-instance-demo.sh
set -euo pipefail
cd "$(dirname "$0")/.."
PG=${PG:-postgres://flutics:flutics@localhost:5432}
DB=flutics_demo
A=8180; B=8280; CLOUD=8095
LOG=/tmp/flutics-demo
mkdir -p $LOG
PIDS=()
cleanup() { for p in "${PIDS[@]}"; do kill "$p" 2>/dev/null || true; done; }
trap cleanup EXIT
for p in $A $B $CLOUD; do
  if curl -s -o /dev/null localhost:$p; then echo "port $p is in use; stop whatever runs there first" >&2; exit 1; fi
done

go build -o bin/flutics-server ./cmd/flutics-server
go build -o bin/flutics-cloud ./cmd/flutics-cloud
psql "$PG/postgres" -qc "drop database if exists $DB with (force)" -c "create database $DB"
psql "$PG/postgres" -qc "drop database if exists flutics_cloud with (force)" -c "create database flutics_cloud"
rm -rf /tmp/flutics-demo-data && mkdir -p /tmp/flutics-demo-data

DATABASE_URL="$PG/flutics_cloud?sslmode=disable" FLUTICS_CLOUD_ADDR=:$CLOUD FLUTICS_CLOUD_ADMIN_TOKEN=demo-admin \
  FLUTICS_CLOUD_LATEST_VERSION=0.1.0 FLUTICS_CLOUD_CHANGELOG_URL=https://flutics.example.com/changelog \
  ./bin/flutics-cloud > $LOG/cloud.log 2>&1 &
PIDS+=($!)

start() { # port instance-id
  local p=$1 id=$2
  env DATABASE_URL="$PG/$DB?sslmode=disable" REDIS_URL="${REDIS_URL:-}" \
    FLUTICS_ADDR=:$p FLUTICS_CONTENT_ADDR=:$((p+1)) FLUTICS_PUBLIC_URL=http://localhost:$p FLUTICS_CONTENT_URL=http://127.0.0.1:$((p+1)) \
    FLUTICS_DATA_DIR=/tmp/flutics-demo-data FLUTICS_SEED=true FLUTICS_INSTANCE_ID=$id FLUTICS_TRUSTED_PROXIES=127.0.0.1,::1 \
    FLUTICS_TELEMETRY_URL=http://127.0.0.1:$CLOUD/v1/telemetry/ping FLUTICS_TELEMETRY_DELAY=10s FLUTICS_DRAIN_DELAY=3s \
    FLUTICS_LOG_LEVEL=debug ./bin/flutics-server > $LOG/$id.log 2>&1 &
  PIDS+=($!)
}
echo "== 1. two instances start at the same moment on an empty database"
start $A i-a; start $B i-b
for p in $A $B; do for i in $(seq 1 90); do curl -sf localhost:$p/readyz >/dev/null && break; sleep 1; done; done
echo "readyz A=$(curl -s -o /dev/null -w '%{http_code}' localhost:$A/readyz) B=$(curl -s -o /dev/null -w '%{http_code}' localhost:$B/readyz)"
psql -At "$PG/$DB" -c "select 'migrations applied: ' || count(*) || ' (each once: ' || (count(*) = count(distinct version)) || ')' from public.flutics_schema_migrations" \
  -c "select 'seeded orgs: ' || count(*) from flutics.orgs" -c "select 'apps: ' || count(*) from flutics.apps"
grep -ah '"cluster"\|msg=cluster' $LOG/i-a.log $LOG/i-b.log | sed 's/^time=[^ ]* //'
grep -ah "telemetry is" $LOG/i-a.log | head -1 | sed 's/^time=[^ ]* //'

echo "== 2. sign-in rate limit (10/min per client IP) shared across instances"
codes=""
for i in $(seq 1 12); do p=$([ $((i%2)) = 1 ] && echo $A || echo $B)
  codes+="$(curl -s -o /dev/null -w '%{http_code}' -X POST localhost:$p/api/v1/auth/login -H 'Content-Type: application/json' \
    -H "Origin: http://localhost:$p" -H 'X-Forwarded-For: 198.51.100.7' -d '{"email":"admin@acme.test","password":"wrong-password"}') "; done
echo "client 198.51.100.7, alternating A/B: $codes"
echo "another client behind the same proxy: $(curl -s -o /dev/null -w '%{http_code}' -X POST localhost:$A/api/v1/auth/login -H 'Content-Type: application/json' \
  -H "Origin: http://localhost:$A" -H 'X-Forwarded-For: 203.0.113.50' -d '{"email":"admin@acme.test","password":"wrong-password"}')"

echo "== 3. app rate limit (update_deal 60/min) shared, events processed exactly once"
TOK=$(curl -s -X POST localhost:$A/api/v1/auth/cli -H 'Content-Type: application/json' -H 'X-Forwarded-For: 192.0.2.10' \
  -d '{"email":"admin@acme.test","password":"flutics-dev","name":"demo"}' | jq -r .token)
WS=acme-sales
DEAL=$(curl -s -X POST localhost:$B/api/v1/w/$WS/apps/fixture-crm/queries/list_deals -H "Authorization: Bearer $TOK" \
  -H 'Content-Type: application/json' -d '{"args":{}}' | jq -r '.rows[0].id')
before=$(psql -At "$PG/$DB" -c "select count(*) from flutics.event_outbox")
ok=0; limited=0
for i in $(seq 1 80); do p=$([ $((i%2)) = 1 ] && echo $A || echo $B)
  c=$(curl -s -o /dev/null -w '%{http_code}' -X POST localhost:$p/api/v1/w/$WS/apps/fixture-crm/actions/update_deal \
    -H "Authorization: Bearer $TOK" -H 'Content-Type: application/json' -d "{\"args\":{\"id\":\"$DEAL\",\"title\":\"Demo $i\"}}")
  [ "$c" = 200 ] && ok=$((ok+1)); [ "$c" = 429 ] && limited=$((limited+1)); done
echo "80 calls alternating A/B: $ok succeeded, $limited got 429"
sleep 3
psql -At "$PG/$DB" -c "select 'outbox rows since start: ' || count(*) from flutics.event_outbox where seq > $before" \
  -c "select 'processed by ' || processed_by || ': ' || count(*) from flutics.event_outbox where seq > $before group by processed_by order by 1" \
  -c "select 'rows with attempts <> 1 or unprocessed: ' || count(*) from flutics.event_outbox where seq > $before and (attempts <> 1 or processed_at is null)" \
  -c "select 'action.executed in flutics.events (update_deal): ' || count(*) from flutics.events where type = 'action.executed' and payload->>'action' = 'update_deal'" \
  -c "select 'duplicate event ids in flutics.events: ' || (count(*) - count(distinct id)) from flutics.events"

echo "== 4. storage setting saved on A is applied on B"
COOKIE=$(mktemp)
CSRF=$(curl -s -c $COOKIE -X POST localhost:$A/api/v1/auth/login -H 'Content-Type: application/json' -H "Origin: http://localhost:$A" \
  -H 'X-Forwarded-For: 192.0.2.11' -d '{"email":"admin@acme.test","password":"flutics-dev"}' | jq -r .csrf_token)
echo "B before: $(curl -s -b $COOKIE localhost:$B/api/v1/admin/cluster | jq -r .storage)"
mkdir -p /tmp/flutics-demo-data/bundles-v2
curl -s -b $COOKIE -X PUT localhost:$A/api/v1/admin/settings/storage -H 'Content-Type: application/json' -H "Origin: http://localhost:$A" \
  -H "X-CSRF-Token: $CSRF" -d '{"config":{"kind":"local","path":"/tmp/flutics-demo-data/bundles-v2"}}' | jq -r '"A saved: " + .active'
sleep 1
grep -ah "storage settings reloaded" $LOG/i-b.log | tail -1 | sed 's/^time=[^ ]* //'
echo "B after: $(curl -s -b $COOKIE localhost:$B/api/v1/admin/cluster | jq -r .storage)"

echo "== 5. telemetry sent once by the cluster"
sleep 25
curl -s localhost:$CLOUD/v1/admin/stats -H 'Authorization: Bearer demo-admin' | jq -c .
psql -At "$PG/flutics_cloud" -c "select 'pings received: ' || count(*) from cloud.pings"
psql -At "$PG/$DB" -c "select 'sent by ' || last_sender || ', status ' || last_status from flutics.telemetry" \
  -c "select 'job last run by ' || last_run_by || ', next run ' || to_char(next_run_at, 'YYYY-MM-DD HH24:MI') from flutics.jobs where name = 'telemetry'"
curl -s localhost:$CLOUD/v1/releases/latest | jq -c .

echo "== 6. MCP over HTTP: initialize on A, call tools on B"
INIT='{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"curl","version":"1"}}}'
curl -s localhost:$A/mcp -H "Authorization: Bearer $TOK" -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' -d "$INIT" | jq -c '.result.serverInfo'
curl -s localhost:$B/mcp -H "Authorization: Bearer $TOK" -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/list"}' | jq -c '[.result.tools[].name]'
curl -s localhost:$B/mcp -H "Authorization: Bearer $TOK" -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"list_apps","arguments":{"workspace":"acme-sales"}}}' | jq -r '.result.content[0].text' | jq -c '[.[].slug]'
echo "no token: $(curl -s -o /dev/null -w '%{http_code}' localhost:$B/mcp -H 'Content-Type: application/json' -d '{}')"

if [ -n "${REDIS_URL:-}" ]; then
  echo "== redis keys"; redis-cli -u "$REDIS_URL" --scan --pattern 'flutics:rl:*' | head -5
fi

echo "== 7. graceful shutdown of B (drain 3s)"
kill -TERM ${PIDS[2]}; sleep 0.5
echo "B readyz while draining: $(curl -s -o /dev/null -w '%{http_code}' localhost:$B/readyz), healthz: $(curl -s -o /dev/null -w '%{http_code}' localhost:$B/healthz)"
sleep 4
grep -ah "shutting down\|msg=stopped" $LOG/i-b.log | sed 's/^time=[^ ]* //'
psql -At "$PG/$DB" -c "select 'instances registered: ' || string_agg(id, ', ') from flutics.instances"
echo "A still serving: $(curl -s -o /dev/null -w '%{http_code}' localhost:$A/readyz)"
