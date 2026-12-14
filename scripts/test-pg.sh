#!/usr/bin/env bash
# Run the Postgres-backed store contract tests against throwaway databases.
#
#   scripts/test-pg.sh                      # starts postgres:16 in podman/docker
#   RHIZ0ME_TEST_PG_URL=postgres://u:p@h:5432  # use an existing server (psql required)
#
# The Factory and Monitor stores have different `nodes` schemas, so each gets its
# own database. The env var RHIZ0ME_TEST_PG_URL has no database path or query string;
# the script appends /<database>?sslmode=disable. It creates and drops the databases.

set -euo pipefail

root="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

runtime=""
name=""
cleanup() {
  if [ -n "$runtime" ] && [ -n "$name" ]; then
    "$runtime" rm -f "$name" >/dev/null 2>&1 || true
  elif [ -n "${admin:-}" ] && command -v psql >/dev/null 2>&1; then
    psql "$admin" -v ON_ERROR_STOP=1 -c "DROP DATABASE IF EXISTS factory_test WITH (FORCE)" >/dev/null 2>&1 || true
    psql "$admin" -v ON_ERROR_STOP=1 -c "DROP DATABASE IF EXISTS monitor_test WITH (FORCE)" >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

if [ -n "${RHIZ0ME_TEST_PG_URL:-}" ]; then
  base="${RHIZ0ME_TEST_PG_URL%/}"
  command -v psql >/dev/null 2>&1 || {
    echo "test-pg: psql is required when RHIZ0ME_TEST_PG_URL is set" >&2
    exit 1
  }
  admin="$base/postgres?sslmode=disable"
  psql_admin() {
    psql "$admin" -v ON_ERROR_STOP=1 -c "$1" >/dev/null
  }
  psql_admin "SELECT 1"
else
  runtime="${CONTAINER_RUNTIME:-}"
  if [ -z "$runtime" ]; then
    runtime="$(command -v podman || command -v docker || true)"
  fi
  if [ -z "$runtime" ]; then
    echo "test-pg: podman or docker is required (or set RHIZ0ME_TEST_PG_URL)" >&2
    exit 1
  fi
  if ! command -v "$runtime" >/dev/null 2>&1; then
    echo "test-pg: container runtime '$runtime' not found" >&2
    exit 1
  fi
  port="${RHIZ0ME_TEST_PG_PORT:-55432}"
  name="rhiz0me-test-pg-$$"
  echo "==> starting postgres:16 (${name}, 127.0.0.1:${port})"
  "$runtime" run -d --rm --name "$name" \
    -e POSTGRES_USER=postgres \
    -e POSTGRES_PASSWORD=test \
    -e POSTGRES_DB=postgres \
    -p "127.0.0.1:${port}:5432" \
    postgres:16 >/dev/null
  for _ in $(seq 1 60); do
    if "$runtime" exec "$name" pg_isready -U postgres >/dev/null 2>&1; then
      break
    fi
    sleep 1
  done
  if ! "$runtime" exec "$name" pg_isready -U postgres >/dev/null 2>&1; then
    echo "test-pg: postgres did not become ready" >&2
    "$runtime" logs "$name" >&2 || true
    exit 1
  fi
  base="postgres://postgres:test@127.0.0.1:${port}"
  psql_admin() {
    "$runtime" exec "$name" psql -U postgres -d postgres -v ON_ERROR_STOP=1 -c "$1" >/dev/null
  }
fi

psql_admin "DROP DATABASE IF EXISTS factory_test WITH (FORCE)"
psql_admin "DROP DATABASE IF EXISTS monitor_test WITH (FORCE)"
psql_admin "CREATE DATABASE factory_test"
psql_admin "CREATE DATABASE monitor_test"

factory_dsn="$base/factory_test?sslmode=disable"
monitor_dsn="$base/monitor_test?sslmode=disable"

echo "==> factory store contract (Postgres)"
RHIZ0ME_TEST_DB="$factory_dsn" go -C services test -count=1 -p 1 \
  ./factory/registry/internal/store/internal/pg/...

echo "==> monitor store contract (Postgres)"
RHIZ0ME_TEST_DB="$monitor_dsn" go -C services test -count=1 -p 1 \
  ./monitor/internal/store/internal/pg/...

echo "Postgres suites passed."
