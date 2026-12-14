#!/bin/sh
# Resolve an Atlas CLI for migration authoring. Prefer a cached pinned build, then
# atlas on PATH, then download the pinned community build into the user cache.
#
#   scripts/atlas.sh migrate diff add_foo --env local
#
# The downloaded binary is arch-specific; only linux-amd64 is supported here.
set -eu

version="${ATLAS_VERSION:-v1.2.0}"
cache="${XDG_CACHE_HOME:-$HOME/.cache}/rhiz0me"
bin="$cache/atlas-$version"

if [ -x "$bin" ]; then
	exec "$bin" "$@"
fi
if command -v atlas >/dev/null 2>&1; then
	exec atlas "$@"
fi

arch="$(uname -m)"
case "$arch" in
	x86_64 | amd64) ;;
	*)
		echo "atlas: unsupported arch $arch; install atlas $version on PATH" >&2
		exit 1
		;;
esac
if ! command -v curl >/dev/null 2>&1; then
	echo "atlas: curl is required to download $version" >&2
	exit 1
fi

mkdir -p "$cache"
tmp="$bin.download.$$"
trap 'rm -f "$tmp"' EXIT
echo "atlas: downloading $version to $bin" >&2
curl -fsSL "https://release.ariga.io/atlas/atlas-community-linux-amd64-$version" -o "$tmp"
chmod +x "$tmp"
mv "$tmp" "$bin"
exec "$bin" "$@"
