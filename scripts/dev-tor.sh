#!/usr/bin/env bash
#
# Run a local tor SOCKS proxy authorized to reach one or more rhiz0me nodes, so
# you can hit a node's endpoints from any HTTP/API client (curl, Postman, …)
# through the proxy — no Tor code in the client.
#
# Usage:
#   ./run.sh <node-folder> [<node-folder> ...]
#
# <node-folder> is a generated node directory containing
#   keys/hs_client_auth.auth_private   (the access credential)
#   manifest.json                      (onion address + id; optional, for the URL)
# as produced by the generator (or downloaded from the registry).
#
# Env:
#   SOCKS_PORT   port the SOCKS proxy listens on (default 9050)

set -euo pipefail

if [ "$#" -lt 1 ]; then
  echo "usage: $0 <node-folder> [<node-folder> ...]" >&2
  exit 1
fi

command -v tor >/dev/null 2>&1 || {
  echo "error: 'tor' not found on PATH (install the Tor daemon, e.g. 'sudo dnf install tor')" >&2
  exit 1
}

here="$(cd "$(dirname "$0")" && pwd)"
state="$here/state"
authdir="$state/authdir"
datadir="$state/data"
socks_port="${SOCKS_PORT:-9050}"

# Fresh authdir each run so a node dropped from the args doesn't linger.
rm -rf "$authdir"
mkdir -p "$authdir" "$datadir"
chmod 700 "$state" "$authdir" "$datadir"

json_get() {
  python3 -c 'import json,sys; print(json.load(open(sys.argv[1])).get(sys.argv[2], ""))' "$1" "$2" 2>/dev/null || true
}

echo "Authorized nodes (management URL on port 80):"
i=0
for node in "$@"; do
  cred="$node/keys/hs_client_auth.auth_private"
  if [ ! -f "$cred" ]; then
    echo "  error: credential not found: $cred" >&2
    exit 1
  fi
  # tor's ClientOnionAuthDir loads every *.auth_private file in the directory;
  # credgen already wrote this file in tor's exact format, so it drops straight in.
  install -m 600 "$cred" "$authdir/node-$i.auth_private"

  manifest="$node/manifest.json"
  if [ -f "$manifest" ] && command -v python3 >/dev/null 2>&1; then
    echo "  http://$(json_get "$manifest" onion_url)/$(json_get "$manifest" id)"
  else
    echo "  credential added from $cred (no manifest.json → URL unknown)"
  fi
  i=$((i + 1))
done

torrc="$state/torrc"
cat >"$torrc" <<EOF
SocksPort $socks_port
DataDirectory $datadir
ClientOnionAuthDir $authdir
EOF

cat <<EOF

torrc:        $torrc
SOCKS proxy:  127.0.0.1:$socks_port   (use SOCKS5h so tor resolves the .onion)

Once tor reports "Bootstrapped 100%", from any client:
  # management plane (port 80): health / config
  curl --socks5-hostname 127.0.0.1:$socks_port http://<onion>/<id>
  # set the proxy port map (onion port -> host:port backend)
  curl --socks5-hostname 127.0.0.1:$socks_port -X POST \\
       -H 'content-type: application/json' -d '{"ports":{"8080":"127.0.0.1:3000"}}' \\
       http://<onion>/<id>
  # reach a mapped proxy port (raw TCP)
  curl --socks5-hostname 127.0.0.1:$socks_port http://<onion>:8080/

Starting tor in the foreground (Ctrl-C to stop)…
EOF

exec tor -f "$torrc"
