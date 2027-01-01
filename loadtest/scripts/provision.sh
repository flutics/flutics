#!/usr/bin/env bash
# Provisions 5 cell orgs, publishes the Business Suite, seeds bulk data.
set -euo pipefail
umask 077
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
REPO="$(cd "$ROOT/.." && pwd)"
APPS_ROOT="${FLUTICS_APPS_DIR:-/tmp/flutics-apps}"
BASE_DOMAIN=cells.test
API_PORT="${FLUTICS_API_PORT:-8080}"
BASE_URL="http://cells.test:${API_PORT}"
ENV_FILE="$ROOT/.env.generated"

for tool in go node python3 curl openssl; do
  command -v "$tool" >/dev/null || { echo "provision: $tool is not installed" >&2; exit 1; }
done
[ -f "$APPS_ROOT/.github/scripts/publish_order.py" ] || {
  echo "provision: no flutics-apps checkout at $APPS_ROOT (git clone it there or set FLUTICS_APPS_DIR)" >&2
  exit 1
}

if [ ! -f "$ENV_FILE" ]; then
  "$ROOT/scripts/gen-env.sh" >/dev/null
fi
# shellcheck disable=SC1090
source "$ENV_FILE"
CELL_ADMIN_TOKEN="${FLUTICS_CELL_ADMIN_TOKEN:?missing admin token in $ENV_FILE}"

"$ROOT/scripts/hosts.sh"

NATIVE=
if [ "${LOADTEST_NATIVE:-}" = 1 ]; then
  NATIVE=1
  [ -n "${LOADTEST_DATABASE_URL:-}" ] || { echo "provision: LOADTEST_DATABASE_URL required for LOADTEST_NATIVE=1" >&2; exit 1; }
fi

if [ -z "$NATIVE" ]; then
  if docker info >/dev/null 2>&1; then
    DOCKER=(docker)
  else
    DOCKER=(sudo docker)
  fi
  COMPOSE=("${DOCKER[@]}" compose -f "$ROOT/docker-compose.yml" --env-file "$ENV_FILE")
  if ! grep -q '^FLUTICS_DISABLE_RATE_LIMIT=' "$ENV_FILE"; then
    echo 'FLUTICS_DISABLE_RATE_LIMIT=1' >>"$ENV_FILE"
    "${COMPOSE[@]}" up -d --force-recreate --wait api
  fi
fi
MOCK_PID=
cleanup() {
  [ -z "$MOCK_PID" ] || kill "$MOCK_PID" 2>/dev/null || true
  if [ -n "$NATIVE" ]; then
    return
  fi
  # Rate limits come back, also when provisioning failed halfway.
  sed -i '/^FLUTICS_DISABLE_RATE_LIMIT=/d' "$ENV_FILE"
  "${COMPOSE[@]}" up -d --force-recreate --wait api
}
trap cleanup EXIT

echo "== build CLI"
mkdir -p "$ROOT/bin"
(cd "$REPO" && go build -o "$ROOT/bin/flutics" ./cmd/flutics)

FL="$ROOT/bin/flutics"
export FLUTICS_CONFIG_DIR="$ROOT/.flutics-config"
mkdir -p "$FLUTICS_CONFIG_DIR"

curl_cell() {
  local method=$1 host=$2 path=$3
  shift 3
  local url="http://${host}:${API_PORT}${path}"
  local proxy=()
  if [ -n "${LOADTEST_HTTP_PROXY:-}" ]; then
    proxy=(--proxy "$LOADTEST_HTTP_PROXY")
  fi
  curl -sfS "${proxy[@]}" -X "$method" -H "Host: $host" \
    -H "Authorization: Bearer ${CELL_ADMIN_TOKEN}" \
    -H "Content-Type: application/json" \
    "$url" "$@"
}

echo "== wait for healthz"
for _ in $(seq 90); do
  curl -sf -m2 "http://127.0.0.1:${API_PORT}/healthz" >/dev/null && break
  sleep 2
done
curl -sf -m5 "http://127.0.0.1:${API_PORT}/healthz" >/dev/null

declare -a ORG_UUIDS=(
  00000000-0000-4000-8000-000000000001
  00000000-0000-4000-8000-000000000002
  00000000-0000-4000-8000-000000000003
  00000000-0000-4000-8000-000000000004
  00000000-0000-4000-8000-000000000005
)

echo "== create orgs via cell admin API"
for i in $(seq 1 5); do
  slug="org${i}"
  host="${slug}.${BASE_DOMAIN}"
  body=$(printf '{"id":"%s","name":"Load Org %s"}' "${ORG_UUIDS[$i - 1]}" "$i")
  curl_cell PUT "$host" "/_cell/v1/orgs/${slug}" -d "$body" >/dev/null || true
done

echo "== hash shared load-test password"
if [ -n "${LOADTEST_PASSWORD:-}" ]; then
  LOAD_PW="$LOADTEST_PASSWORD"
elif [ -f "$ROOT/.loadtest-password" ]; then
  LOAD_PW=$(<"$ROOT/.loadtest-password")
else
  LOAD_PW="lt-$(openssl rand -hex 16)"
fi
export LOADTEST_PASSWORD="$LOAD_PW"
PW_HASH=$(cd "$REPO" && go run ./loadtest/tools/hashpw "$LOAD_PW")
# Escape single quotes for SQL literal.
PW_SQL=${PW_HASH//\'/\'\'}

echo "== provision users + groups (SQL)"
# Load-test provisioning only: use the cluster superuser so RLS can be bypassed for seed SQL.
psql_exec() {
  if [ -n "$NATIVE" ]; then
    psql "$LOADTEST_DATABASE_URL" -v ON_ERROR_STOP=1 "$@"
    return
  fi
  "${COMPOSE[@]}" exec -T -e PGPASSWORD=flutics db \
    psql -v ON_ERROR_STOP=1 -U postgres -d flutics "$@"
}
LOAD_GROUPS=(ops-admin sales sales-manager finance warehouse purchasing production shipping exec marketing legal people purchasing-lead)

for i in $(seq 1 5); do
  slug="org${i}"
  oid="${ORG_UUIDS[$i - 1]}"
  psql_exec -c "select 1 from flutics.orgs where slug='${slug}'" >/dev/null
  ws_id=$(psql_exec -tA -c "select id::text from flutics.workspaces where org_id='${oid}' and slug='default'")
  admin_email="${slug}-admin@load.test"
  psql_exec <<EOSQL
insert into flutics.users (id, org_id, email, name, password_hash, source, status, is_instance_admin)
select gen_random_uuid(), '${oid}', '${admin_email}', '${slug} Admin', '${PW_SQL}', 'local', 'active', true
where not exists (select 1 from flutics.users where org_id='${oid}' and email='${admin_email}');
EOSQL
  admin_id=$(psql_exec -tA -c "select id::text from flutics.users where org_id='${oid}' and email='${admin_email}'")
  psql_exec -c "insert into flutics.org_members(org_id,user_id,role) values ('${oid}','${admin_id}','admin') on conflict do nothing"
  psql_exec -c "insert into flutics.workspace_members(workspace_id,user_id,org_id,source) values ('${ws_id}','${admin_id}','${oid}','local') on conflict do nothing"
  owner_role=$(psql_exec -tA -c "select id::text from flutics.roles where workspace_id is null and org_id='${oid}' and name='Owner' limit 1")
  [ -n "$owner_role" ] || { echo "provision: no Owner role for org $oid" >&2; exit 1; }
  psql_exec -c "insert into flutics.role_bindings(workspace_id,role_id,subject_type,subject_id,org_id)
    values ('${ws_id}','${owner_role}'::uuid,'user','${admin_id}','${oid}') on conflict do nothing"
  for g in "${LOAD_GROUPS[@]}"; do
    psql_exec -c "insert into flutics.groups(workspace_id,org_id,name,slug) values ('${ws_id}','${oid}','${g}','${g}') on conflict do nothing"
    psql_exec -c "insert into flutics.group_members(group_id,user_id,org_id)
      select g.id,'${admin_id}',g.org_id from flutics.groups g where g.workspace_id='${ws_id}' and g.slug='${g}' on conflict do nothing"
  done
  for u in 1 2 3 4; do
    uemail="${slug}-user${u}@load.test"
    psql_exec <<EOSQL
insert into flutics.users (id, org_id, email, name, password_hash, source, status)
select gen_random_uuid(), '${oid}', '${uemail}', '${slug} User ${u}', '${PW_SQL}', 'local', 'active'
where not exists (select 1 from flutics.users where org_id='${oid}' and email='${uemail}');
EOSQL
    uid=$(psql_exec -tA -c "select id::text from flutics.users where org_id='${oid}' and email='${uemail}'")
    psql_exec -c "insert into flutics.org_members(org_id,user_id,role) values ('${oid}','${uid}','member') on conflict do nothing"
    psql_exec -c "insert into flutics.workspace_members(workspace_id,user_id,org_id,source) values ('${ws_id}','${uid}','${oid}','local') on conflict do nothing"
    psql_exec -c "insert into flutics.group_members(group_id,user_id,org_id)
      select g.id,'${uid}',g.org_id from flutics.groups g where g.workspace_id='${ws_id}' and g.slug in ('sales','warehouse','finance') on conflict do nothing"
  done
  member_role=$(psql_exec -tA -c "select id::text from flutics.roles where workspace_id is null and org_id='${oid}' and name='Member' limit 1")
  psql_exec -c "insert into flutics.role_bindings(workspace_id,role_id,subject_type,subject_id,org_id)
    select '${ws_id}','${member_role}'::uuid,'group',g.id,g.org_id from flutics.groups g
    where g.workspace_id='${ws_id}' and g.slug in ('sales','warehouse','finance','ops-admin')
    on conflict do nothing"
done

printf '%s' "$LOAD_PW" >"$ROOT/.loadtest-password"
chmod 600 "$ROOT/.loadtest-password"

mapfile -t PUBLISH_ORDER < <(cd "$APPS_ROOT" && python3 .github/scripts/publish_order.py --all)
[ "${#PUBLISH_ORDER[@]}" -gt 0 ] || { echo "provision: no apps to publish" >&2; exit 1; }
unset GROUPS 2>/dev/null || true
if [ -n "$NATIVE" ]; then
  PSQL="psql $LOADTEST_DATABASE_URL" bash "$ROOT/scripts/fix-groups.sh"
else
  PSQL="${COMPOSE[*]} exec -T db psql -U postgres -d flutics" bash "$ROOT/scripts/fix-groups.sh"
fi

echo "== marketplace keys mock (signed publish for cell mode)"
if [ ! -f "$ROOT/.mp-keys/ed25519.pub" ]; then
  (cd "$REPO" && go run ./loadtest/tools/gen-mp-keys)
fi
(cd "$REPO" && go build -o "$ROOT/bin/mp-keys-server" ./loadtest/tools/mp-keys-server)
LOADTEST_MP_KID=loadtest-k1 "$ROOT/bin/mp-keys-server" -pub "$ROOT/.mp-keys/ed25519.pub" \
  >>"$ROOT/mp-keys.log" 2>&1 &
MOCK_PID=$!
for _ in $(seq 30); do
  curl -sf --noproxy '*' http://127.0.0.1:19999/marketplace/v1/keys >/dev/null && break
  sleep 1
done
kill -0 "$MOCK_PID" 2>/dev/null && curl -sf --noproxy '*' http://127.0.0.1:19999/marketplace/v1/keys >/dev/null || {
  echo "marketplace keys mock did not start on :19999" >&2
  exit 1
}

publish_signed() {
  (cd "$REPO" && go run ./loadtest/tools/publish-signed --dir "$1" --workspace default \
    --key "$ROOT/.mp-keys/ed25519.key" --kid loadtest-k1)
}

echo "== publish ${#PUBLISH_ORDER[@]} apps and the rt-ping fixture to each org (marketplace-signed, dependency order)"
for i in $(seq 1 5); do
  slug="org${i}"
  host="${slug}.${BASE_DOMAIN}"
  url="http://${host}:${API_PORT}"
  email="${slug}-admin@load.test"
  "$FL" login --url "$url" --email "$email" --password-stdin <"$ROOT/.loadtest-password" >/dev/null
  export FLUTICS_CONFIG_DIR FLUTICS_WORKSPACE=default
  for app in "${PUBLISH_ORDER[@]}"; do
    echo "   $slug: $(basename "$app")"
    publish_signed "$APPS_ROOT/$app"
  done
  echo "   $slug: rt-ping (loadtest fixture)"
  publish_signed "$ROOT/fixtures/rt-ping"
done

echo "== bulk seed (contacts, accounts, products, stock, orders)"
for i in $(seq 1 5); do
  slug="org${i}"
  url="http://${slug}.${BASE_DOMAIN}:${API_PORT}"
  email="${slug}-admin@load.test"
  "$FL" login --url "$url" --email "$email" --password-stdin <"$ROOT/.loadtest-password" >/dev/null
  FLUTICS_PUBLIC_URL="http://cells.test:${API_PORT}" FLUTICS_PORT="${API_PORT}" \
    NODE_USE_ENV_PROXY=1 \
    node "$ROOT/scripts/seed-bulk.mjs" --org "$slug" --url "$url" --workspace default \
    --contacts 600 --accounts 120 --products 80 --orders 200
done

echo "provision: ok"
