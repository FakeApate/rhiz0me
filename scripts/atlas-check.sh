#!/bin/sh
# atlas drift check: fail if a store's schema.sql no longer matches its committed
# migrations/ (i.e. schema.sql was edited without running `make migration`). Run by
# pre-commit. Non-mutating: it replays the migration dir into an in-memory dev DB
# and diffs that against schema.sql via `atlas schema diff`.
#
# atlas is a dev-only tool. If it is not installed, this warns and skips rather
# than blocking the commit (CI is the backstop). Bypass once with: git commit --no-verify
set -eu

# Resolve the pinned atlas binary, then any atlas on PATH.
ATLAS_VERSION=v1.2.0
gobin="$(go env GOPATH 2>/dev/null)/bin"
if [ -x "$gobin/atlas-$ATLAS_VERSION" ]; then
	ATLAS="$gobin/atlas-$ATLAS_VERSION"
elif [ -x "$gobin/atlas" ]; then
	ATLAS="$gobin/atlas"
elif command -v atlas >/dev/null 2>&1; then
	ATLAS=atlas
else
	echo "atlas-check: atlas not installed, skipping drift check (run 'make migration' to install it)" >&2
	exit 0
fi

repo_root="$(cd "$(dirname "$0")/.." && pwd)"
status=0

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
		--dev-url "sqlite://dev?mode=memory" 2>/dev/null)" || {
		echo "atlas-check: $dir: atlas schema diff failed" >&2
		status=1
		continue
	}
	if ! printf '%s' "$out" | grep -q "Schemas are synced"; then
		echo "atlas-check: $dir: schema.sql differs from migrations/. Run:" >&2
		echo "    cd $dir && make -C \"$repo_root/${dir%%/*}\" migration NAME=<change>" >&2
		printf '%s\n' "$out" | sed 's/^/    /' >&2
		status=1
	fi
done

exit "$status"
