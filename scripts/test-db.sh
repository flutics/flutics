#!/usr/bin/env bash
# Throwaway Postgres for Go DB tests. Exports MEADOW_TEST_DATABASE_URL; fails on SKIP.
set -euo pipefail

PKGS="${PKGS:-./...}"
PORT="${TEST_DB_PORT:-0}"
LOG="$(mktemp)"
PASS="$(openssl rand -hex 16)"
DOCKER_CID=""
PGDATA=""
PG_CTL=""
PG_BIN=""
cleanup() {
	if [ -n "$DOCKER_CID" ]; then
		docker rm -f "$DOCKER_CID" >/dev/null 2>&1 || true
	fi
	if [ -n "$PGDATA" ] && [ -n "$PG_CTL" ]; then
		"$PG_CTL" -D "$PGDATA" -m fast -w stop >/dev/null 2>&1 || true
		rm -rf "$PGDATA"
	fi
	rm -f "$LOG"
}
trap cleanup EXIT

pick_port() {
	if [ "$PORT" = "0" ] || [ -z "$PORT" ]; then
		PORT="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()')"
	fi
}

sql_owner() {
	local q="$1"
	if [ -n "$DOCKER_CID" ]; then
		docker exec -i "$DOCKER_CID" psql -U postgres -d postgres -v ON_ERROR_STOP=1 -c "$q" >/dev/null
	else
		PGPASSWORD="" env PATH="$PG_BIN:$PATH" psql -h 127.0.0.1 -p "$PORT" -U meadow_owner -d postgres -v ON_ERROR_STOP=1 -c "$q" >/dev/null
	fi
}

bootstrap_roles() {
	sql_owner "do \$\$ begin
		if not exists (select from pg_roles where rolname = 'meadow') then
			create role meadow login password '${PASS}' nosuperuser nocreatedb nobypassrls;
		else
			alter role meadow with password '${PASS}' nosuperuser nocreatedb nobypassrls;
		end if;
	end \$\$;"
	sql_owner "alter role meadow createdb createrole;"
	sql_owner "grant all privileges on database postgres to meadow;"
}

start_docker() {
	pick_port
	DOCKER_CID="$(docker run -d --rm -e POSTGRES_HOST_AUTH_METHOD=trust -p "127.0.0.1:${PORT}:5432" postgres:16)"
	for _ in $(seq 1 60); do
		if docker exec "$DOCKER_CID" pg_isready -U postgres -q 2>/dev/null; then
			break
		fi
		sleep 0.5
	done
	docker exec "$DOCKER_CID" pg_isready -U postgres -q
	bootstrap_roles
	export MEADOW_TEST_DATABASE_URL="postgres://meadow:${PASS}@127.0.0.1:${PORT}/postgres?sslmode=disable"
}

find_pg_bin() {
	local d
	for d in $(ls -d /usr/lib/postgresql/*/bin 2>/dev/null | sort -V); do
		if [ -x "$d/initdb" ]; then
			echo "$d"
			return
		fi
	done
	if d="$(dirname "$(command -v initdb 2>/dev/null || true)")" && [ -n "$d" ] && [ -x "$d/initdb" ]; then
		echo "$d"
		return
	fi
	echo ""
}

start_local() {
	PG_BIN="$(find_pg_bin)"
	if [ -z "$PG_BIN" ]; then
		echo "test-db: need docker or postgres server binaries (initdb/pg_ctl)" >&2
		exit 1
	fi
	PG_CTL="$PG_BIN/pg_ctl"
	pick_port
	PGDATA="$(mktemp -d)"
	"$PG_BIN/initdb" -D "$PGDATA" -U meadow_owner -A trust >/dev/null
	"$PG_CTL" -D "$PGDATA" -o "-p $PORT -c listen_addresses=127.0.0.1" -w start >/dev/null
	bootstrap_roles
	export MEADOW_TEST_DATABASE_URL="postgres://meadow:${PASS}@127.0.0.1:${PORT}/postgres?sslmode=disable"
}

if command -v docker >/dev/null 2>&1; then
	start_docker
else
	start_local
fi

echo "test-db: MEADOW_TEST_DATABASE_URL set (password not printed)"
set +e
go test -v -count=1 $PKGS 2>&1 | tee "$LOG"
TEST_EXIT="${PIPESTATUS[0]}"
set -e

if grep -Fe '--- SKIP:' -e 'postgres not available' -e 'set MEADOW_TEST_DATABASE_URL' "$LOG" >/dev/null; then
	echo "test-db: FAIL — one or more tests SKIPPED (missing Postgres)" >&2
	exit 1
fi
if [ "$TEST_EXIT" -ne 0 ]; then
	echo "test-db: FAIL — go test exit $TEST_EXIT" >&2
	exit "$TEST_EXIT"
fi
echo "test-db: PASS"