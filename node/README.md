# node

The hardened agent. One static Rust binary per host, run as a Tor v3 onion service with
restricted discovery.

## What it is

- A Tor onion service whose identity is compiled in. `credgen` mints the keys; the `Factory`
  points the build at them through `HS_KEY_PATH`, `HS_CLIENT_AUTH_PATH`, and `NODE_ID`. The
  onion address is known before the binary ships.
- A JSON control plane on the onion's management port (80), scoped to the node id:
  - `GET /<id>` returns `HealthResponse`: the current config, host telemetry, and the user.
  - `POST /<id>` replaces `NodeConfig` (`ports` and `inventory`).
  - `GET /<id>/sysinfo` returns the configured host source files verbatim.
- A port proxy. Every other onion virtual port maps through `ports` to an upstream; a bare
  `host:port` is a raw byte splice, an `http://host:port` target forwards HTTP with a rewritten
  `Host` header (and tunnels WebSocket upgrades).

The node is diskless. Config lives in RAM, and the Tor cache and state live under an ephemeral
runtime directory recreated on each start. The `Monitor` re-pushes desired config after a
restart.

## Keys and test material

`node/tests/fixtures/` holds committed, test-only material (`cfg(test)`): a fresh onion identity
and a client-auth public line. `cargo test` needs no local keys. A real build embeds the paths
the `Factory` passes at mint time.

Local development keys live in `node/keys/` (gitignored) and are minted by `just bootstrap`. They
are never shipped.

Sibling crates with their own `Cargo.lock` and no workspace membership:

- `node/keyfmt`: the identity-key serialization, client-auth `descriptor:x25519` encoding, and
  `.onion` derivation shared by the node, `credgen`, and the `Factory`.
- `node/credgen`: the minter used by the `Factory` and by `just bootstrap`.

## Build

The `Factory` builds each node with `cargo-zigbuild` for a static musl target:

```
x86_64-unknown-linux-musl
arm-unknown-linux-musleabihf
```

`just mint` runs the same path locally. Native `cargo build` and `cargo test` work for
development; a release node is the musl build with the path scrub, build-id removal, and
`.comment` strip described in [chapter 08](../docs/architecture/08_concepts.md).

## Features

The only cargo feature is `debug-logging` (off by default): tracing to stderr, request logging,
and config dumps. The `dbg` profile enables it.

## Tests

```sh
cargo test                 # node, with the committed fixtures
cd keyfmt && cargo test --features mint
cd credgen && cargo test
```
