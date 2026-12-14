#!/usr/bin/env bash
# Runs once on a fresh data dir (postgres /docker-entrypoint-initdb.d). Creates the
# per-service roles + databases from the FACTORY_/MONITOR_ credentials passed in the
# environment (compose interpolates them from deploy/.env). Passwords are passed to psql
# over stdin (a here-doc), never on argv, so they don't appear in `ps`. Generate passwords
# without single quotes (e.g. openssl rand -hex 24) so the interpolation below is safe.
set -euo pipefail

create_role_db() {
	local user="$1" pass="$2" db="$3"
	psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<-EOSQL
		CREATE ROLE "$user" LOGIN PASSWORD '$pass';
		CREATE DATABASE "$db" OWNER "$user";
	EOSQL
}

create_role_db "$FACTORY_DB_USER" "$FACTORY_DB_PASSWORD" trust
create_role_db "$MONITOR_DB_USER" "$MONITOR_DB_PASSWORD" config
