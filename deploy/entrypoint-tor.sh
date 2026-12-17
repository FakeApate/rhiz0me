#!/bin/sh
# Write a torrc, start the vault watcher, and run the tor daemon in the foreground.
#   SOCKS_PORT  port the SOCKS5 proxy listens on (default 9050)
#
# Client auth comes only from the watcher (vault-watch.sh): tor gets no
# ClientOnionAuthDir, because its startup scan would load every credential in the
# vault, revoked ones included.
set -eu

DATA=/var/lib/tor
RUN=/run/tor
CONTROL_SOCK="$RUN/control.sock"
COOKIE="$RUN/control.authcookie"
SOCKS_PORT="${SOCKS_PORT:-9050}"

# The container runs as a fixed non-root uid (matched to the factory builder so
# the shared /vault perms line up -- see Dockerfile.tor-client). $DATA and $RUN are
# created and owned by that user in the image; we only (re)assert perms here, never
# chown to root (which would fail unprivileged and isn't ours to own).
mkdir -p "$DATA" "$RUN"
# tor requires its DataDirectory and the control-socket dir to be owned by the
# user running tor and mode 0700. The image bakes them owned by `app` (10001),
# but the rootless-Podman dev override runs this container as root (uid 0), so
# re-assert ownership+perms for the *current* user. Under a rootful non-root
# deploy this resolves to `app` chowning to itself -- a no-op. Best-effort so a
# read-only/pre-owned mount can't hard-fail us under `set -e`.
chown -R "$(id -u):$(id -g)" "$DATA" "$RUN" 2>/dev/null || true
chmod 700 "$DATA" "$RUN" 2>/dev/null || true

# The control socket lives on a private in-container path (never on ops-net) and is
# cookie-authenticated, so only this container's watcher can drive tor.
cat >/tmp/torrc <<EOF
SocksPort 0.0.0.0:${SOCKS_PORT}
DataDirectory ${DATA}
ControlSocket ${CONTROL_SOCK}
CookieAuthentication 1
CookieAuthFile ${COOKIE}
Log notice stdout
EOF

VAULT=/vault RUN="$RUN" /usr/local/bin/vault-watch.sh &

# Binding SOCKS to 0.0.0.0 lets the monitor container reach it over ops-net. Never
# publish it: this is an open proxy onto the credential-holding tor client.
echo "tor: SOCKS5 on 0.0.0.0:${SOCKS_PORT} (ops-net only), client auth from /vault via the watcher"
exec tor -f /tmp/torrc
