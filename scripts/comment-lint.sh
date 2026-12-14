#!/bin/sh
# comment-style lint on staged additions (see CONTRIBUTING.md). Run by pre-commit.
#
# Enforces the project's comment rules on newly-added lines only, so existing
# code is never rescanned:
#   ERROR (blocks the commit): an em-dash in a comment or prose, whether typed as
#     a double-hyphen with surrounding spaces or the literal em-dash character. Use
#     a comma, semicolon, or period instead. CLI flags such as "--release" are
#     unaffected (they have no surrounding spaces).
#   WARNING (never blocks): history-narration markers ("no longer", "anymore",
#     "used to"). These are heuristic, so they only nudge; review and rewrite to
#     present tense if real.
#
# Bypass once with: git commit --no-verify
set -eu

# Limit to text and code files; skip generated, vendored, and this linter itself
# (its matcher necessarily contains the very patterns it forbids).
is_scoped() {
	case "$1" in
	scripts/comment-lint.sh) return 1 ;;
	*/gen/* | */internal/gen/* | */src/gen/* | node/src/wire/* | */node_modules/* | */dist/* | */target/*) return 1 ;;
	esac
	case "$1" in
	*.go | *.rs | *.ts | *.tsx | *.css | *.mjs | *.md | *.sh | *.yaml | *.yml | *.toml | Dockerfile.* | */Dockerfile.*) return 0 ;;
	*) return 1 ;;
	esac
}

results="$(mktemp)"
trap 'rm -f "$results"' EXIT

# Walk staged files (added/copied/modified). Tracked paths have no spaces here.
git diff --cached --name-only --diff-filter=ACM | while IFS= read -r f; do
	is_scoped "$f" || continue
	# --unified=0: only added/removed lines, no context. awk tracks the new-file
	# line number from each hunk header and inspects added lines.
	git diff --cached --unified=0 -- "$f" | awk -v file="$f" '
		/^@@/ { match($0, /\+[0-9]+/); ln = substr($0, RSTART + 1, RLENGTH - 1) + 0; next }
		/^\+\+\+/ { next }
		/^\+/ {
			line = substr($0, 2)
			if ((line ~ / -- / && line !~ /---/) || index(line, "—") > 0)
				printf "%s:%d: ERROR em-dash (use a comma, semicolon, or period): %s\n", file, ln, line
			low = tolower(line)
			if (low ~ /no longer|anymore|used to|no read-back/)
				printf "%s:%d: WARN history-marker: %s\n", file, ln, line
			ln++
			next
		}
		/^-/ { next }
	' >>"$results"
done

[ -s "$results" ] || exit 0

warns="$(grep -c ': WARN ' "$results" || true)"
errs="$(grep -c ': ERROR ' "$results" || true)"

if [ "${warns:-0}" -gt 0 ]; then
	echo "comment-lint: history-narration markers (warning, not blocking):" >&2
	grep ': WARN ' "$results" | sed 's/^/  /' >&2
	echo >&2
fi

if [ "${errs:-0}" -gt 0 ]; then
	echo "comment-lint: em-dashes are not allowed in comments/prose:" >&2
	grep ': ERROR ' "$results" | sed 's/^/  /' >&2
	echo >&2
	echo "Fix the lines above (or bypass with: git commit --no-verify)." >&2
	exit 1
fi

exit 0
