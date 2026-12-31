#!/bin/sh
# Runs once on an empty Postgres data directory (Compose / official image).
set -e
psql -v ON_ERROR_STOP=1 -v pw="$POSTGRES_PASSWORD" --username "$POSTGRES_USER" <<'EOSQL'
CREATE ROLE flutics LOGIN CREATEROLE PASSWORD :'pw';
CREATE DATABASE flutics OWNER flutics;
EOSQL
