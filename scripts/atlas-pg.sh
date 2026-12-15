#!/usr/bin/env bash
# Run Atlas in db/ with a throwaway Postgres as its dev database.
#
#   scripts/atlas-pg.sh migrate diff add_foo --env config
#
# Atlas's own docker:// dev database needs Docker; this works with podman too.

set -euo pipefail

root="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
runtime="${CONTAINER_RUNTIME:-$(command -v podman || command -v docker || true)}"
if [ -z "$runtime" ]; then
  echo "atlas-pg: podman or docker is required" >&2
  exit 1
fi
port="${RHIZ0ME_ATLAS_PG_PORT:-55433}"
name="rhiz0me-atlas-pg-$$"
trap '"$runtime" rm -f "$name" >/dev/null 2>&1 || true' EXIT

"$runtime" run -d --rm --name "$name" -e POSTGRES_PASSWORD=dev -e POSTGRES_DB=dev \
  -p "127.0.0.1:${port}:5432" postgres:16 >/dev/null
# The image first starts a setup server on the socket only, so wait for TCP.
for _ in $(seq 1 60); do
  "$runtime" exec "$name" pg_isready -q -h 127.0.0.1 -U postgres && break
  sleep 1
done

cd "$root/db"
ATLAS_DEV_URL="postgres://postgres:dev@127.0.0.1:${port}/dev?sslmode=disable&search_path=public" \
  "$root/scripts/atlas.sh" "$@"
