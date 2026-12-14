#!/bin/sh
# Fail when any Go file under the given directories is not gofmt-clean.
# Usage: scripts/gofmt-check.sh services operator
set -eu

[ "$#" -gt 0 ] || set -- .

out="$(find "$@" -name '*.go' -not -path '*/vendor/*' -not -path '*/node_modules/*' -exec gofmt -l {} +)"
if [ -n "$out" ]; then
	echo "gofmt needed:" >&2
	printf '%s\n' "$out" >&2
	exit 1
fi
