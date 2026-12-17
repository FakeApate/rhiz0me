#!/bin/sh
# Keep tor's client-auth keys in step with the vault, over tor's control socket.
#   VAULT  the credential vault (default /vault)
#   RUN    tor's run dir holding control.sock and control.authcookie (default /run/tor)
#
# The vault is write-only for the factory (ADR 0006): it adds <id>.auth_private at
# mint and <id>.revoked at revoke, and never deletes. The watcher adds each
# credential without a marker with ONION_CLIENT_AUTH_ADD (in memory only) and drops
# it with ONION_CLIENT_AUTH_REMOVE once its marker appears: surgical, affecting only
# the target onion, never existing connections. scripts/vault-watch-test.sh tests it.
set -eu

VAULT="${VAULT:-/vault}"
RUN="${RUN:-/run/tor}"
CONTROL_SOCK="$RUN/control.sock"
COOKIE="$RUN/control.authcookie"
# Remembers id -> onion addr as we add, so a revocation (whose inotify event carries
# only the filename) can resolve the address to remove. Ephemeral: it lives in
# $RUN and is rebuilt from the vault by the startup reconcile.
AUTHMAP="$RUN/authmap"

# control runs one authenticated control-protocol command and logs tor's reply,
# prefixed for grepping. $1 is the command line (without AUTHENTICATE/QUIT).
control() {
	cmd=$1
	tag=$2
	cookie_hex=$(od -An -tx1 "$COOKIE" | tr -d ' \n')
	printf 'AUTHENTICATE %s\r\n%s\r\nQUIT\r\n' "$cookie_hex" "$cmd" \
		| socat - "UNIX-CONNECT:$CONTROL_SOCK" 2>/dev/null \
		| tr -d '\r' \
		| sed "s/^/tor-watch ${tag}: /" || true
}

# add_cred registers one vault credential file with the running tor. The file is
# in tor's ClientOnionAuthDir format:
#   <onion-addr>:descriptor:x25519:<base32-privkey>
# but ONION_CLIENT_AUTH_ADD wants the key as base64, so we transcode the blob
# (base32 -> raw 32 bytes -> base64) first. We also remember id -> addr so a later
# revocation can remove it. A credential whose node is marked revoked is skipped.
# Re-adding a key tor already has returns a non-fatal status.
add_cred() {
	f=$1
	id=${f##*/}
	id=${id%.auth_private}
	[ -e "$VAULT/$id.revoked" ] && return 0
	line=$(head -n1 "$f" 2>/dev/null) || return 0
	case "$line" in
		*:descriptor:x25519:*) ;;
		*) return 0 ;; # not a client-auth file; skip
	esac
	addr=${line%%:*}    # 56-char onion address, no .onion suffix
	key_b32=${line##*:} # base32 x25519 private key (ClientOnionAuthDir format)

	# base32 -d needs padding to a multiple of 8 chars; the file is unpadded.
	pad=$key_b32
	while [ $(( ${#pad} % 8 )) -ne 0 ]; do pad="${pad}="; done
	key_b64=$(printf '%s' "$pad" | base32 -d 2>/dev/null | base64 | tr -d '\n')
	if [ -z "$key_b64" ]; then
		echo "tor-watch ${addr}: skipping; could not decode x25519 key"
		return 0
	fi

	printf '%s' "$addr" >"$AUTHMAP/$id"
	control "ONION_CLIENT_AUTH_ADD $addr x25519:$key_b64" "$addr"
}

# remove_cred drops the credential of a revoked node (its <id>.revoked marker
# appeared, or an operator deleted the credential file by hand). The event carries
# only the filename, so we resolve the onion address from the id -> addr map
# recorded at add time.
remove_cred() {
	id=$1
	mapf="$AUTHMAP/$id"
	[ -f "$mapf" ] || return 0
	addr=$(cat "$mapf")
	rm -f "$mapf"
	[ -n "$addr" ] || return 0
	# Log the verb explicitly (control() only echoes tor's reply) so revocation is observable.
	echo "tor-watch ${addr}: ONION_CLIENT_AUTH_REMOVE"
	control "ONION_CLIENT_AUTH_REMOVE $addr" "$addr"
}

# watch_vault waits for tor's control socket to come up, adds every credential in
# the vault that has no revocation marker, then adds credentials and removes revoked
# ones as files appear. Tor holds them in memory only, so a restart starts clean and
# a node revoked while tor was down is simply never added.
watch_vault() {
	mkdir -p "$AUTHMAP"
	while [ ! -S "$CONTROL_SOCK" ] || [ ! -r "$COOKIE" ]; do sleep 0.5; done

	# Watch before the first scan, so a file that lands during the scan is still seen.
	# Seeing a credential twice is harmless: tor keeps a key it already has.
	events="$RUN/vault-events"
	rm -f "$events"
	mkfifo "$events"
	exec 3<>"$events"
	inotifywait -m -e close_write -e moved_to -e delete -e moved_from \
		--format '%e|%f' "$VAULT" >"$events" 2>"$RUN/vault-watch.err" &
	watcher=$!
	until grep -q 'Watches established' "$RUN/vault-watch.err" 2>/dev/null; do
		if ! kill -0 "$watcher" 2>/dev/null; then
			echo "tor-watch: inotifywait failed: $(cat "$RUN/vault-watch.err")"
			return 1
		fi
		sleep 0.1
	done

	echo "tor-watch: control socket up; reconciling vault"
	for f in "$VAULT"/*.auth_private; do
		[ -e "$f" ] && add_cred "$f"
	done
	echo "tor-watch: watching $VAULT for credential changes"
	while IFS='|' read -r ev name <&3; do
		case "$name|$ev" in
			*.auth_private\|*CLOSE_WRITE* | *.auth_private\|*MOVED_TO*) add_cred "$VAULT/$name" ;;
			*.auth_private\|*DELETE* | *.auth_private\|*MOVED_FROM*) remove_cred "${name%.auth_private}" ;;
			*.revoked\|*CLOSE_WRITE* | *.revoked\|*MOVED_TO*) remove_cred "${name%.revoked}" ;;
		esac
	done
}

watch_vault
