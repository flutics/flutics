#!/bin/sh
# Integration tests against shared test Postgres (does not start a server).
set -eu

PKGS="${PKGS:-./...}"
MIGDIR="internal/db/migrations"

if [ -z "${FLUTICS_TEST_PG_URL:-}" ]; then
	if [ -f "${HOME}/.config/flutics/testpg.env" ]; then
		# shellcheck disable=SC1090
		. "${HOME}/.config/flutics/testpg.env"
		export FLUTICS_TEST_PG_URL FLUTICS_TEST_PG_APP_URL
	fi
fi
if [ -z "${FLUTICS_TEST_PG_URL:-}" ]; then
	echo "run scripts/testpg-up.sh" >&2
	exit 2
fi

find_psql() {
	for d in /usr/lib/postgresql/*/bin "${HOME}/.local/share/mise/installs/postgres"/*/bin; do
		[ -x "$d/psql" ] && PSQL="$d/psql" && return 0
	done
	PSQL=$(command -v psql) || {
		echo "test-db: psql not found" >&2
		exit 1
	}
}
find_psql

HASH=$(cat "$MIGDIR"/*.sql | sha256sum | cut -c1-12)
TMPL="flutics_tmpl_${HASH}"
TESTDB="test_$(head -c6 /dev/urandom | od -An -tx1 | tr -d ' \n')"

admin_url_for_db() {
	_base="$FLUTICS_TEST_PG_URL"
	_q=""
	case "$_base" in
		*\?*) _q="?${_base#*\?}"; _base="${_base%%\?*}" ;;
	esac
	_host="${_base%/*}"
	printf '%s/%s%s' "$_host" "$1" "$_q"
}

drop_testdb() {
	"$PSQL" "$FLUTICS_TEST_PG_URL" -v ON_ERROR_STOP=1 -q -c "DROP DATABASE IF EXISTS ${TESTDB}" 2>/dev/null || true
}

lock_pid=""
release_lock() {
	if [ -n "$lock_pid" ]; then
		kill "$lock_pid" 2>/dev/null || true
		wait "$lock_pid" 2>/dev/null || true
		lock_pid=""
	fi
}

hold_advisory_lock() {
	"$PSQL" "$FLUTICS_TEST_PG_URL" -v ON_ERROR_STOP=1 -q <<-EOSQL &
		SELECT pg_advisory_lock(42);
		SELECT pg_sleep(86400);
	EOSQL
	lock_pid=$!
	sleep 0.2
}

grant_app_role() {
	db=$1
	"$PSQL" "$(admin_url_for_db "$db")" -v ON_ERROR_STOP=1 -q <<-EOSQL
		GRANT CONNECT ON DATABASE ${db} TO flutics_test_app;
		GRANT USAGE ON SCHEMA public TO flutics_test_app;
		GRANT USAGE ON SCHEMA flutics TO flutics_test_app;
		GRANT USAGE ON SCHEMA flutics_rt TO flutics_test_app;
		GRANT SELECT, INSERT, UPDATE, DELETE, TRUNCATE ON ALL TABLES IN SCHEMA public TO flutics_test_app;
		GRANT SELECT, INSERT, UPDATE, DELETE, TRUNCATE ON ALL TABLES IN SCHEMA flutics TO flutics_test_app;
		GRANT SELECT, INSERT, UPDATE, DELETE, TRUNCATE ON ALL TABLES IN SCHEMA flutics_rt TO flutics_test_app;
		GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO flutics_test_app;
		GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA flutics TO flutics_test_app;
		GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA flutics_rt TO flutics_test_app;
	EOSQL
}

template_app_granted() {
	"$PSQL" "$(admin_url_for_db "$1")" -Atqc "SELECT has_schema_privilege('flutics_test_app','flutics','USAGE')"
}

ensure_template() {
	exists=$("$PSQL" "$FLUTICS_TEST_PG_URL" -Atqc "SELECT 1 FROM pg_database WHERE datname = '${TMPL}'" 2>/dev/null || echo "")
	if [ "$exists" = "1" ]; then
		is_tmpl=$("$PSQL" "$FLUTICS_TEST_PG_URL" -Atqc "SELECT datistemplate FROM pg_database WHERE datname = '${TMPL}'")
		if [ "$is_tmpl" != "t" ]; then
			"$PSQL" "$FLUTICS_TEST_PG_URL" -v ON_ERROR_STOP=1 -q -c "DROP DATABASE ${TMPL} WITH (FORCE)"
			exists=0
		fi
	fi
	if [ "$exists" = "1" ]; then
		if [ "$(template_app_granted "$TMPL")" != "t" ]; then
			grant_app_role "$TMPL"
		fi
		return 0
	fi
	hold_advisory_lock
	exists=$("$PSQL" "$FLUTICS_TEST_PG_URL" -Atqc "SELECT 1 FROM pg_database WHERE datname = '${TMPL}'")
	if [ "$exists" = "1" ]; then
		release_lock
		return 0
	fi
	"$PSQL" "$FLUTICS_TEST_PG_URL" -v ON_ERROR_STOP=1 -q -c "CREATE DATABASE ${TMPL} OWNER flutics_test_admin"
	if ! go run ./cmd/migrate-test-core "$(admin_url_for_db "$TMPL")"; then
		"$PSQL" "$FLUTICS_TEST_PG_URL" -v ON_ERROR_STOP=1 -q -c "DROP DATABASE ${TMPL} WITH (FORCE)"
		release_lock
		exit 1
	fi
	grant_app_role "$TMPL"
	"$PSQL" "$FLUTICS_TEST_PG_URL" -v ON_ERROR_STOP=1 -q -c "ALTER DATABASE ${TMPL} IS_TEMPLATE true"
	for old in $("$PSQL" "$FLUTICS_TEST_PG_URL" -Atqc "SELECT datname FROM pg_database WHERE datname LIKE 'flutics_tmpl_%' AND datname <> '${TMPL}'"); do
		[ -z "$old" ] && continue
		"$PSQL" "$FLUTICS_TEST_PG_URL" -v ON_ERROR_STOP=1 -q -c "DROP DATABASE IF EXISTS ${old}" 2>/dev/null || true
	done
	release_lock
}

ensure_template

"$PSQL" "$FLUTICS_TEST_PG_URL" -v ON_ERROR_STOP=1 -q -c "CREATE DATABASE ${TESTDB} TEMPLATE ${TMPL} OWNER flutics_test_admin"
trap 'drop_testdb' EXIT INT TERM

export FLUTICS_TEST_DATABASE_URL="$(admin_url_for_db "$TESTDB")"
export FLUTICS_TEST_PG_TEMPLATE="$TMPL"

LOG=$(mktemp)
set +e
go test -count=1 -p 2 -timeout "${GOTEST_TIMEOUT:-30m}" -v ${GOTESTFLAGS:-} $PKGS >"$LOG" 2>&1
TEST_RC=$?
set -e
cat "$LOG"

SKIPS=$(grep -c '^--- SKIP:' "$LOG" || true)
DB_SKIPS=$(grep -c 'flutics-testdb: no database' "$LOG" || true)
FAILS=$(grep -cE '^FAIL\t|^--- FAIL:' "$LOG" || true)
OK=$(grep -cE '^ok[[:space:]]' "$LOG" || true)
rm -f "$LOG"

echo "test-db: ok=${OK} fail=${FAILS} skip=${SKIPS} db_skip=${DB_SKIPS}"

if [ "$DB_SKIPS" -gt 0 ]; then
	echo "test-db: database-gated skips (expected 0)" >&2
	exit 1
fi
exit "$TEST_RC"