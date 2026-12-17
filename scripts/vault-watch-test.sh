#!/usr/bin/env bash
#
# Run deploy/vault-watch.sh against a temporary vault and a fake tor control socket, and
# check that it adds live credentials, skips revoked ones, and removes a credential once
# its revocation marker appears. Needs inotifywait (inotify-tools) and socat.

set -euo pipefail

root="$(cd "$(dirname "$0")/.." && pwd)"
work="$(mktemp -d)"
pids=()
cleanup() {
	kill "${pids[@]}" 2>/dev/null || true
	rm -rf "$work"
}
trap cleanup EXIT

vault="$work/vault"
run="$work/run"
log="$work/commands.log"
mkdir -p "$vault" "$run"
printf 'cookie' >"$run/control.authcookie"
touch "$log"

# The fake tor appends every control command it receives to commands.log.
socat "UNIX-LISTEN:$run/control.sock,fork" "SYSTEM:cat >>$log" &
pids+=($!)

# cred writes a credential the way the factory does: one ClientOnionAuthDir line.
cred() {
	local id=$1 addr=$2 key
	key="$(head -c 32 /dev/urandom | base32 | tr -d '=')"
	printf '%s:descriptor:x25519:%s\n' "$addr" "$key" >"$vault/$id.auth_private"
}

wait_for() {
	local pattern=$1 file=$2
	for _ in $(seq 100); do
		grep -q "$pattern" "$file" && return 0
		sleep 0.1
	done
	echo "FAIL: no \"$pattern\" in $file:" >&2
	cat "$file" >&2
	exit 1
}

addr() { printf "%0.s$1" $(seq 56); }
live="$(addr l)" gone="$(addr g)" new="$(addr n)"

cred live "$live"
cred gone "$gone"
touch "$vault/gone.revoked"

VAULT="$vault" RUN="$run" sh "$root/deploy/vault-watch.sh" >"$work/watch.log" 2>&1 &
pids+=($!)
wait_for "watching $vault" "$work/watch.log"
wait_for "ONION_CLIENT_AUTH_ADD $live " "$log"

cred new "$new"
wait_for "ONION_CLIENT_AUTH_ADD $new " "$log"
touch "$vault/new.revoked"
wait_for "ONION_CLIENT_AUTH_REMOVE $new" "$log"

if grep -q "$gone" "$log"; then
	echo "FAIL: the revoked credential was added" >&2
	exit 1
fi
if grep -q "ONION_CLIENT_AUTH_REMOVE $live" "$log"; then
	echo "FAIL: the live credential was removed" >&2
	exit 1
fi
echo "vault-watch: ok"
