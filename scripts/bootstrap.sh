#!/usr/bin/env bash
# Bootstrap a local Rhiz0me checkout: mint dev key material and wire deploy/.env.
#
# Everything written here is gitignored. The node tests do NOT depend on this script
# (they embed committed test fixtures); it is for running or minting nodes locally.
#
# Usage:
#   scripts/bootstrap.sh             # keys + .env
#   scripts/bootstrap.sh --keys-only # keys + .env only

set -euo pipefail

root="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

keys_only=0
case "${1:-}" in
  "") ;;
  --keys-only) keys_only=1 ;;
  *) echo "bootstrap: unknown argument ${1:-}" >&2; exit 2 ;;
esac

need() {
  if ! command -v "$1" >/dev/null 2>&1; then
    echo "bootstrap: missing $1 ($2)" >&2
    exit 1
  fi
}
need cargo "install the Rust toolchain via https://rustup.rs"
need go "install Go"

mkdir -p node/keys
chmod 700 node/keys

# --- onion identity + client-auth --------------------------------------------
identity_files=(hs_identity.key hs_client_auth.pub hs_client_auth.auth_private hs_onion)
present=0
for f in "${identity_files[@]}"; do
  [ -f "node/keys/$f" ] && present=$((present + 1))
done
if [ "$present" -eq 0 ]; then
  echo "==> minting dev onion identity and client-auth (credgen)"
  cargo run --quiet --manifest-path node/credgen/Cargo.toml -- node/keys/hs_identity.key
elif [ "$present" -ne "${#identity_files[@]}" ]; then
  echo "bootstrap: partial identity key set in node/keys; remove node/keys and re-run" >&2
  exit 1
else
  echo "==> dev identity keys present"
fi

chmod 600 node/keys/hs_identity.key node/keys/hs_client_auth.auth_private
chmod 644 node/keys/hs_client_auth.pub node/keys/hs_onion

# --- deploy/.env --------------------------------------------------------------
env_file="deploy/.env"
created_env=0
if [ ! -f "$env_file" ]; then
  cp deploy/.env.example "$env_file"
  chmod 600 "$env_file"
  created_env=1
  echo "==> wrote $env_file from .env.example"

  gen_hex() {
    if command -v openssl >/dev/null 2>&1; then
      openssl rand -hex 24
    else
      od -An -v -tx1 /dev/urandom | tr -d ' \n' | cut -c1-48
    fi
  }
  for key in POSTGRES_PASSWORD FACTORY_DB_PASSWORD MONITOR_DB_PASSWORD; do
    val="$(gen_hex)"
    sed -i "s|^$key=.*|$key=$val|" "$env_file"
  done
fi
chmod 600 "$env_file"

onion="$(cat node/keys/hs_onion 2>/dev/null || true)"

if [ "$keys_only" -eq 1 ]; then
  echo
  echo "Dev keys ready."
  [ -n "$onion" ] && echo "Dev onion: $onion"
  exit 0
fi

echo
echo "Bootstrap complete."
[ -n "$onion" ] && echo "Dev onion:  $onion"
echo "Next:       just check"
echo "Then:       just stack-up   (compose stack; first build is heavy)"
echo "TUI:        go -C operator run .    (needs the stack or a monitor to talk to)"
echo
if [ "$created_env" -eq 1 ]; then
  echo "deploy/.env was generated with random Postgres passwords."
fi
