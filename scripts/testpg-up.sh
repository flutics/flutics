#!/bin/sh
# Shared Flutics integration-test Postgres (one per host). Idempotent.
set -eu

CONF_DIR="${HOME}/.config/flutics"
ENV_FILE="${CONF_DIR}/testpg.env"
PORT=55432
HOST=127.0.0.1
CONTAINER=flutics-testpg
MODE=""
DATADIR=""
PG_BIN=""
LOGFILE="${CONF_DIR}/testpg.log"

mkdir -p "$CONF_DIR"
chmod 700 "$CONF_DIR"

randpass() {
	openssl rand -hex 16
}

pg_bin_ok() {
	[ -x "$1/pg_ctl" ] && [ -x "$1/initdb" ] && [ -x "$1/psql" ]
}

find_pg_bin_for_major() {
	_major="$1"
	for d in "/usr/lib/postgresql/${_major}/bin" "${HOME}/.local/share/mise/installs/postgres/${_major}"*/bin; do
		[ -d "$d" ] || continue
		if pg_bin_ok "$d"; then
			PG_BIN="$d"
			return 0
		fi
	done
	# Cluster first created with a PATH install (e.g. Homebrew): accept PATH binaries of the same major.
	_p=$(command -v pg_ctl 2>/dev/null || true)
	if [ -n "$_p" ] && pg_bin_ok "$(dirname "$_p")" && "$_p" --version | grep -q " ${_major}[. ]"; then
		PG_BIN=$(dirname "$_p")
		return 0
	fi
	return 1
}

find_pg_bin() {
	_newest=""
	for d in /usr/lib/postgresql/*/bin "${HOME}/.local/share/mise/installs/postgres"/*/bin; do
		[ -d "$d" ] || continue
		pg_bin_ok "$d" && _newest="$d"
	done
	if [ -z "$_newest" ]; then
		_p=$(command -v pg_ctl 2>/dev/null || true)
		[ -n "$_p" ] && _newest=$(dirname "$_p")
	fi
	[ -n "$_newest" ] || return 1
	PG_BIN="$_newest"
}

pick_pg_bin() {
	pick_datadir
	if [ -f "$DATADIR/PG_VERSION" ]; then
		_major=$(sed 's/\..*//' "$DATADIR/PG_VERSION")
		find_pg_bin_for_major "$_major" || {
			echo "testpg-up: no postgres ${_major} binaries for existing data directory ${DATADIR}" >&2
			exit 1
		}
	else
		find_pg_bin || {
			echo "testpg-up: no postgres binaries (initdb/pg_ctl)" >&2
			exit 1
		}
	fi
}

pick_datadir() {
	# Reuse an existing data dir: free-space probing flips between runs and would pick a different cluster.
	for d in /dev/shm/flutics-testpg "${HOME}/.flutics-testpg"; do
		if [ -f "$d/PG_VERSION" ]; then
			DATADIR=$d
			return
		fi
	done
	if [ -w /dev/shm ] 2>/dev/null; then
		avail=$(df -m /dev/shm 2>/dev/null | awk 'NR==2 {print $4}')
		if [ -n "$avail" ] && [ "$avail" -ge 1024 ]; then
			DATADIR=/dev/shm/flutics-testpg
			return
		fi
	fi
	DATADIR="${HOME}/.flutics-testpg"
}

write_env_if_missing() {
	if [ -f "$ENV_FILE" ] && grep -q '^FLUTICS_TEST_PG_URL=' "$ENV_FILE"; then
		return 0
	fi
	admin_pass=$(randpass)
	app_pass=$(randpass)
	umask 077
	cat >"$ENV_FILE" <<EOF
FLUTICS_TEST_PG_URL=postgres://flutics_test_admin:${admin_pass}@${HOST}:${PORT}/postgres?sslmode=disable
FLUTICS_TEST_PG_APP_URL=postgres://flutics_test_app:${app_pass}@${HOST}:${PORT}/postgres?sslmode=disable
EOF
	chmod 600 "$ENV_FILE"
}

url_user() { echo "$1" | sed -n 's|.*://\([^:]*\):.*|\1|p'; }
url_pass() { echo "$1" | sed -n 's|.*://[^:]*:\([^@]*\)@.*|\1|p'; }

bootstrap_super_psql() {
	if [ "$MODE" = docker ]; then
		docker exec -i "$CONTAINER" psql -U postgres -d postgres -v ON_ERROR_STOP=1 "$@"
	else
		"$PG_BIN/psql" -h "$HOST" -p "$PORT" -U postgres -d postgres -v ON_ERROR_STOP=1 "$@"
	fi
}

admin_psql() {
	# shellcheck disable=SC1090
	. "$ENV_FILE"
	"$PG_BIN/psql" "$FLUTICS_TEST_PG_URL" -v ON_ERROR_STOP=1 "$@"
}

ensure_roles() {
	write_env_if_missing
	# shellcheck disable=SC1090
	. "$ENV_FILE"
	admin_pass=$(url_pass "$FLUTICS_TEST_PG_URL")
	app_pass=$(url_pass "$FLUTICS_TEST_PG_APP_URL")
	bootstrap_super_psql <<-EOSQL
		DO \$\$
		BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'flutics_test_admin') THEN
				CREATE ROLE flutics_test_admin LOGIN PASSWORD '${admin_pass}' CREATEDB CREATEROLE NOSUPERUSER;
			ELSE
				ALTER ROLE flutics_test_admin WITH LOGIN PASSWORD '${admin_pass}' CREATEDB CREATEROLE NOSUPERUSER;
			END IF;
			IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'flutics_test_app') THEN
				CREATE ROLE flutics_test_app LOGIN PASSWORD '${app_pass}' NOSUPERUSER NOBYPASSRLS;
			ELSE
				ALTER ROLE flutics_test_app WITH LOGIN PASSWORD '${app_pass}' NOSUPERUSER NOBYPASSRLS;
			END IF;
		END
		\$\$;
		-- PG16+ only: lets the admin SET ROLE to roles it creates (internal/seed tests create a database owned by one).
		DO \$\$
		BEGIN
			IF current_setting('server_version_num')::int >= 160000 THEN
				ALTER ROLE flutics_test_admin SET createrole_self_grant = 'set, inherit';
			END IF;
		END
		\$\$;
	EOSQL
}

start_docker() {
	if docker ps --format '{{.Names}}' | grep -qx "$CONTAINER"; then
		return 0
	fi
	if docker ps -a --format '{{.Names}}' | grep -qx "$CONTAINER"; then
		docker start "$CONTAINER" >/dev/null
		wait_docker
		return
	fi
	docker run -d \
		--name "$CONTAINER" \
		--restart unless-stopped \
		-e POSTGRES_PASSWORD="$(randpass)" \
		-p "${HOST}:${PORT}:5432" \
		--tmpfs /var/lib/postgresql/data:rw,size=1g \
		--shm-size=128m \
		postgres:16 \
		-c shared_buffers=64MB \
		-c max_connections=50 \
		-c fsync=off \
		-c synchronous_commit=off \
		-c full_page_writes=off \
		-c work_mem=4MB >/dev/null
	wait_docker
}

wait_docker() {
	i=0
	while [ "$i" -lt 60 ]; do
		if docker exec "$CONTAINER" pg_isready -h 127.0.0.1 -U postgres -q 2>/dev/null; then
			break
		fi
		i=$((i + 1))
		sleep 1
	done
	docker exec "$CONTAINER" pg_isready -h 127.0.0.1 -U postgres -q
}

configure_local_conf() {
	cat >>"$DATADIR/postgresql.conf" <<EOF
listen_addresses = '${HOST}'
port = ${PORT}
shared_buffers = 64MB
max_connections = 50
fsync = off
synchronous_commit = off
full_page_writes = off
work_mem = 4MB
EOF
	echo "host all all ${HOST}/32 trust" >>"$DATADIR/pg_hba.conf"
	echo "local all all trust" >>"$DATADIR/pg_hba.conf"
}

start_local() {
	pick_pg_bin
	if [ ! -f "$DATADIR/PG_VERSION" ]; then
		mkdir -p "$DATADIR"
		"$PG_BIN/initdb" -D "$DATADIR" -U postgres -A trust >/dev/null
		configure_local_conf
	fi
	if "$PG_BIN/pg_ctl" -D "$DATADIR" status >/dev/null 2>&1; then
		return 0
	fi
	"$PG_BIN/pg_ctl" -D "$DATADIR" -l "$LOGFILE" -w start -o "-c listen_addresses=${HOST} -p ${PORT}"
}

if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
	MODE=docker
	start_docker
else
	MODE=local
	start_local
fi
ensure_roles
echo "testpg-up: ok (${MODE})"