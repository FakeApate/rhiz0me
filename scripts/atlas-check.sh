#!/bin/sh
# Atlas drift check, run by pre-commit and CI. It changes nothing and needs no database server:
#   - every atlas.sum matches its migration files;
#   - each SQLite schema.sql matches its migrations/, replayed into an in-memory database.
# scripts/atlas.sh downloads atlas when it is missing. Bypass once with: git commit --no-verify
set -eu

repo_root="$(cd "$(dirname "$0")/.." && pwd)"
ATLAS="$repo_root/scripts/atlas.sh"
status=0

for migdir in \
	db/trust/migrations \
	db/config/migrations \
	services/factory/registry/internal/store/internal/sqlite/migrations \
	services/monitor/internal/store/internal/sqlite/migrations; do
	if ! "$ATLAS" migrate validate --dir "file://$repo_root/$migdir" >/dev/null; then
		echo "atlas-check: $migdir: atlas.sum is missing or stale. After a manual edit, run:" >&2
		echo "    scripts/atlas.sh migrate hash --dir file://$migdir" >&2
		status=1
	fi
done

# Each entry is "schema_dir:migrations_dir" (both relative to repo root).
# The migrations dir may differ from the schema dir when impls are nested.
checks="
services/factory/registry:services/factory/registry/internal/store/internal/sqlite/migrations
services/monitor/internal/store:services/monitor/internal/store/internal/sqlite/migrations
"

for entry in $checks; do
	dir="${entry%%:*}"
	migdir="${entry##*:}"
	d="$repo_root/$dir"
	[ -f "$d/schema.sql" ] || continue
	out="$(cd "$d" && "$ATLAS" schema diff \
		--from "file://$repo_root/$migdir?format=atlas" \
		--to "file://schema.sql" \
		--dev-url "sqlite://dev?mode=memory")" || {
		echo "atlas-check: $dir: atlas schema diff failed" >&2
		status=1
		continue
	}
	if ! printf '%s' "$out" | grep -q "Schemas are synced"; then
		echo "atlas-check: $dir: schema.sql differs from migrations/. Run the matching recipe:" >&2
		echo "    just db-migration-factory <name>   or   just db-migration-monitor <name>" >&2
		printf '%s\n' "$out" | sed 's/^/    /' >&2
		status=1
	fi
done

exit "$status"
