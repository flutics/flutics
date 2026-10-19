#!/usr/bin/env bash
# Runs two meadow-server instances against one fresh Postgres database (and,
# with REDIS_URL set, one Redis) plus a local meadow-cloud collector, then
# checks that state is shared: migrations race, sign-in and app rate limits,
# events processed once, a settings change seen by both, telemetry sent once,
# MCP answered by either instance, graceful shutdown.
#
#   scripts/multi-instance-demo.sh                      # Postgres only
#   REDIS_URL=redis://127.0.0.1:6379/2 scripts/multi-instance-demo.sh
set -euo pipefail
cd "$(dirname "$0")/.."
PG=${PG:-postgres://meadow:meadow@localhost:5432}
DB=meadow_demo
A=8180; B=8280; CLOUD=8095
LOG=/tmp/meadow-demo
mkdir -p $LOG
PIDS=()
cleanup() { for p in "${PIDS[@]}"; do kill "$p" 2>/dev/null || true; done; }
trap cleanup EXIT
for p in $A $B $CLOUD; do
  if curl -s -o /dev/null localhost:$p; then echo "port $p is in use; stop whatever runs there first" >&2; exit 1; fi
done

go build -o bin/meadow-server ./cmd/meadow-server
go build -o bin/meadow-cloud ./cmd/meadow-cloud
psql "$PG/postgres" -qc "drop database if exists $DB with (force)" -c "create database $DB"
psql "$PG/postgres" -qc "drop database if exists meadow_cloud with (force)" -c "create database meadow_cloud"
rm -rf /tmp/meadow-demo-data && mkdir -p /tmp/meadow-demo-data

DATABASE_URL="$PG/meadow_cloud?sslmode=disable" MEADOW_CLOUD_ADDR=:$CLOUD MEADOW_CLOUD_ADMIN_TOKEN=demo-admin \
  MEADOW_CLOUD_LATEST_VERSION=0.1.0 MEADOW_CLOUD_CHANGELOG_URL=https://meadow.example.com/changelog \
  ./bin/meadow-cloud > $LOG/cloud.log 2>&1 &
PIDS+=($!)

start() { # port instance-id
  local p=$1 id=$2
  env DATABASE_URL="$PG/$DB?sslmode=disable" REDIS_URL="${REDIS_URL:-}" \
    MEADOW_ADDR=:$p MEADOW_CONTENT_ADDR=:$((p+1)) MEADOW_PUBLIC_URL=http://localhost:$p MEADOW_CONTENT_URL=http://127.0.0.1:$((p+1)) \
    MEADOW_DATA_DIR=/tmp/meadow-demo-data MEADOW_SEED=true MEADOW_INSTANCE_ID=$id MEADOW_TRUSTED_PROXIES=127.0.0.1,::1 \
    MEADOW_TELEMETRY_URL=http://127.0.0.1:$CLOUD/v1/telemetry/ping MEADOW_TELEMETRY_DELAY=10s MEADOW_DRAIN_DELAY=3s \
    MEADOW_LOG_LEVEL=debug ./bin/meadow-server > $LOG/$id.log 2>&1 &
  PIDS+=($!)
}
echo "== 1. two instances start at the same moment on an empty database"
start $A i-a; start $B i-b
for p in $A $B; do for i in $(seq 1 90); do curl -sf localhost:$p/readyz >/dev/null && break; sleep 1; done; done
echo "readyz A=$(curl -s -o /dev/null -w '%{http_code}' localhost:$A/readyz) B=$(curl -s -o /dev/null -w '%{http_code}' localhost:$B/readyz)"
psql -At "$PG/$DB" -c "select 'migrations applied: ' || count(*) || ' (each once: ' || (count(*) = count(distinct version)) || ')' from public.meadow_schema_migrations" \
  -c "select 'seeded orgs: ' || count(*) from meadow.orgs" -c "select 'apps: ' || count(*) from meadow.apps"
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
  -d '{"email":"admin@acme.test","password":"meadow-dev","name":"demo"}' | jq -r .token)
WS=acme-sales
DEAL=$(curl -s -X POST localhost:$B/api/v1/workspaces/$WS/apps/fixture-crm/queries/list_deals -H "Authorization: Bearer $TOK" \
  -H 'Content-Type: application/json' -d '{"args":{}}' | jq -r '.rows[0].id')
before=$(psql -At "$PG/$DB" -c "select count(*) from meadow.event_outbox")
ok=0; limited=0
for i in $(seq 1 80); do p=$([ $((i%2)) = 1 ] && echo $A || echo $B)
  c=$(curl -s -o /dev/null -w '%{http_code}' -X POST localhost:$p/api/v1/workspaces/$WS/apps/fixture-crm/actions/update_deal \
    -H "Authorization: Bearer $TOK" -H 'Content-Type: application/json' -d "{\"args\":{\"id\":\"$DEAL\",\"title\":\"Demo $i\"}}")
  [ "$c" = 200 ] && ok=$((ok+1)); [ "$c" = 429 ] && limited=$((limited+1)); done
echo "80 calls alternating A/B: $ok succeeded, $limited got 429"
sleep 3
psql -At "$PG/$DB" -c "select 'outbox rows since start: ' || count(*) from meadow.event_outbox where seq > $before" \
  -c "select 'processed by ' || processed_by || ': ' || count(*) from meadow.event_outbox where seq > $before group by processed_by order by 1" \
  -c "select 'rows with attempts <> 1 or unprocessed: ' || count(*) from meadow.event_outbox where seq > $before and (attempts <> 1 or processed_at is null)" \
  -c "select 'action.executed in meadow.events (update_deal): ' || count(*) from meadow.events where type = 'action.executed' and payload->>'action' = 'update_deal'" \
  -c "select 'duplicate event ids in meadow.events: ' || (count(*) - count(distinct id)) from meadow.events"

echo "== 4. storage setting saved on A is applied on B"
COOKIE=$(mktemp)
CSRF=$(curl -s -c $COOKIE -X POST localhost:$A/api/v1/auth/login -H 'Content-Type: application/json' -H "Origin: http://localhost:$A" \
  -H 'X-Forwarded-For: 192.0.2.11' -d '{"email":"admin@acme.test","password":"meadow-dev"}' | jq -r .csrf_token)
echo "B before: $(curl -s -b $COOKIE localhost:$B/api/v1/admin/cluster | jq -r .storage)"
mkdir -p /tmp/meadow-demo-data/bundles-v2
curl -s -b $COOKIE -X PUT localhost:$A/api/v1/admin/settings/storage -H 'Content-Type: application/json' -H "Origin: http://localhost:$A" \
  -H "X-CSRF-Token: $CSRF" -d '{"config":{"kind":"local","path":"/tmp/meadow-demo-data/bundles-v2"}}' | jq -r '"A saved: " + .active'
sleep 1
grep -ah "storage settings reloaded" $LOG/i-b.log | tail -1 | sed 's/^time=[^ ]* //'
echo "B after: $(curl -s -b $COOKIE localhost:$B/api/v1/admin/cluster | jq -r .storage)"

echo "== 5. telemetry sent once by the cluster"
sleep 25
curl -s localhost:$CLOUD/v1/admin/stats -H 'Authorization: Bearer demo-admin' | jq -c .
psql -At "$PG/meadow_cloud" -c "select 'pings received: ' || count(*) from cloud.pings"
psql -At "$PG/$DB" -c "select 'sent by ' || last_sender || ', status ' || last_status from meadow.telemetry" \
  -c "select 'job last run by ' || last_run_by || ', next run ' || to_char(next_run_at, 'YYYY-MM-DD HH24:MI') from meadow.jobs where name = 'telemetry'"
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
  echo "== redis keys"; redis-cli -u "$REDIS_URL" --scan --pattern 'meadow:rl:*' | head -5
fi

echo "== 7. graceful shutdown of B (drain 3s)"
kill -TERM ${PIDS[2]}; sleep 0.5
echo "B readyz while draining: $(curl -s -o /dev/null -w '%{http_code}' localhost:$B/readyz), healthz: $(curl -s -o /dev/null -w '%{http_code}' localhost:$B/healthz)"
sleep 4
grep -ah "shutting down\|msg=stopped" $LOG/i-b.log | sed 's/^time=[^ ]* //'
psql -At "$PG/$DB" -c "select 'instances registered: ' || string_agg(id, ', ') from meadow.instances"
echo "A still serving: $(curl -s -o /dev/null -w '%{http_code}' localhost:$A/readyz)"
