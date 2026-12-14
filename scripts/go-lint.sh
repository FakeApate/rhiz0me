#!/bin/sh
# Blocking gofmt + go vet for one Go module. Run by pre-commit (the module's
# `make lint` only reports gofmt findings; here unformatted files fail the commit).
# Usage: scripts/go-lint.sh <module-dir>
set -eu

dir="$1"
cd "$dir"

unformatted="$(gofmt -l .)"
if [ -n "$unformatted" ]; then
	echo "gofmt: $dir has unformatted files (run 'gofmt -w .'):" >&2
	printf '%s\n' "$unformatted" | sed 's/^/  /' >&2
	exit 1
fi

go vet ./...
