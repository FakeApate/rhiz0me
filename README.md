# Rhiz0me

Rhiz0me is a decentralized **honeypot monitoring server** for honeypot hosts. It mints,
certifies, and monitors hardened agents (`Node`s) that run as Tor v3 onion services, discoverable
only by a holder of the right client-auth credential. There is no central, addressable control
plane: the operator drives a private estate of nodes, not a shared public service.

Each `Node` is a sensor on a honeypot host the operator owns and deliberately exposes to
attack. The host is expected to be compromised, and the recorded actor controls it. A prod
build is therefore silent, carries no build fingerprint, and writes nothing to disk: an actor
who identifies the sensor changes behavior, and the recording loses its value. See
[ADR 0011](docs/decisions/0011-sensor-opacity-on-a-compromised-host.md).

## What it does

- **Mints nodes.** The `Factory` builds a `Node` binary per host with a pre-minted onion identity
  and client-auth credential compile-time baked in, and certifies the binary through the `Trust DB`.
- **Watches the estate.** The `Monitor` mirrors the roster, probes each node over Tor, and pushes
  reachability and host telemetry to the `Operator` live.
- **Configures nodes.** Port maps are pushed through the Monitor and reconciled on every
  successful probe. The node is diskless, so the Monitor is the durable source
  of intent.
- **Proxies services.** Every onion virtual port other than management maps to an upstream on the
  host: a raw TCP splice, or an HTTP forward with a rewritten `Host` header.

A node observes and proxies. It does not attack, spread, escalate privilege, or alter its host.
It runs only the code compiled into it, and the only inputs it accepts at runtime are its config
and the client-auth credential minted with it. The port proxy reaches services on the honeypot
over Tor, including a control port an actor opens there, so the operator can characterize it
from outside the host.

## Quick start

Prerequisites: Rust 1.85+ (2024 edition), Go 1.26+, `just`, and a container engine
(`podman`, or `docker` with `CONTAINER_RUNTIME=docker`). Minting nodes additionally needs `zig`,
`cargo-zigbuild`, and the `x86_64-unknown-linux-musl`/`arm-unknown-linux-musleabihf` targets.

```sh
git clone https://github.com/FakeApate/rhiz0me.git
cd rhiz0me

just bootstrap            # dev keys + deploy/.env
just check                # headless build, tests, linters, generated-code checks
just build-operator-cli   # ./operatorctl at the repo root
just stack-up             # build and run the compose stack (first build is heavy)
just mint-operator me     # ./operatorctl-me-linux-amd64, the only client the services accept
./operatorctl-me-linux-amd64   # no arguments opens the terminal UI
```

The services accept only operators minted by the `Factory` (pinned mTLS, ADR 0009). A plain
`just build-operator-cli` binary carries no identity and cannot connect. Revoke a minted operator
with `podman exec builder registry operators revoke <name>`.

`just bootstrap` writes only gitignored material: `node/keys/` and `deploy/.env`. It never
overwrites an existing key.

### Talk to the services without the TUI

```sh
# Mint a node (runs a full Rust build inside the Factory; watch it in the TUI or with --json)
./operatorctl nodes mint --profile prod --arch x86_64

# List the estate and one node's monitoring view
./operatorctl monitor ls
./operatorctl monitor inspect <node-id>

# Live estate view (TUI on a terminal, JSON snapshots when piped)
./operatorctl monitor watch

# Push a port map and inspect the host
./operatorctl monitor config set <node-id> --port 8080=127.0.0.1:3000
./operatorctl monitor sysinfo <node-id>
./operatorctl monitor inventory <node-id>

# Audit and build history
./operatorctl monitor events
./operatorctl monitor builds
```

The TUI (`operatorctl` with no arguments) lists the estate with per-node state. `enter` opens a
node, `tab` and `1`-`5` switch between Ports, Inventory, Sysinfo, Health and Events, `/` filters,
`d` downloads the node, `c` copies its onion address, `R` revokes it, `?` shows every key and `q`
quits.

## Layout

| Path | Language | Role |
|------|----------|------|
| [`node/`](node/) | Rust | The hardened agent and its standalone sibling crates: [`keyfmt/`](node/keyfmt/) (onion key formats) and [`credgen/`](node/credgen/) (the minter). The agent is the `Factory`'s build input; its identity is baked at compile time. |
| [`services/`](services/) | Go | One module: `factory/` (registry, builder, Trust DB) and `monitor/` (roster mirror, prober, build mirror, gateway), plus `cmd/migrate` (`rhiz0me-migrate`). Binaries: `registry`, `monitor`, `rhiz0me-migrate`. |
| [`gen/`](gen/) | Go | Generated protobuf and Connect code shared by `services` and `operator`. Regenerate with `just proto-gen`, never by hand. |
| [`operator/`](operator/) | Go | One binary: the `operatorctl` CLI (with args) and a Bubble Tea v2 terminal UI (no args). `client/` Connect wrapper, `console/` live read-model, `internal/tui` the TUI. |
| [`contracts/`](contracts/) | proto + JSON Schema | Cross-component seams: `proto/` (factory.v1, monitor.v1) and `node-protocol/` (JSON over Tor). |
| [`db/`](db/) | SQL | The shared Postgres: `trust` (Factory) and `config` (Monitor) schemas, migrations, and Atlas authoring config. |
| [`deploy/`](deploy/) | config | Compose stack, Dockerfiles, the Tor client entrypoint, and the Postgres init. |
| [`docs/`](docs/) | Markdown | Architecture (arc42), ADRs, design notes, scope, and history. |
| [`scripts/`](scripts/) | shell | Bootstrap and gate helpers. |

## Architecture

The architecture under [`docs/`](docs/) is the source of truth. Start with the context and scope
and the building block view:

- [`docs/architecture/03_context_and_scope.md`](docs/architecture/03_context_and_scope.md)
- [`docs/architecture/05_building_block_view.md`](docs/architecture/05_building_block_view.md)
- [`docs/architecture/06_runtime_view.md`](docs/architecture/06_runtime_view.md)
- [`docs/decisions/`](docs/decisions/) for the decision record.

## Seams

| Seam | Protocol | Contract |
|------|----------|----------|
| `Operator` to `Factory` | Connect over mTLS (TLS 1.3, pinned Ed25519 keys) | [`contracts/proto/factory/v1`](contracts/proto/factory/v1/factory.proto) (`factory.v1`) |
| `Operator` to `Monitor` | Connect over mTLS (TLS 1.3, pinned Ed25519 keys) | [`contracts/proto/monitor/v1`](contracts/proto/monitor/v1/monitor.proto) (`monitor.v1`) |
| `Monitor` to `Factory` | Connect over mTLS (TLS 1.3, pinned Ed25519 keys) | `factory.v1` |
| `Monitor` to `Node` | JSON over Tor | [`contracts/node-protocol/messages.schema.json`](contracts/node-protocol/messages.schema.json) |
| Services to `Datastore` | SQL (Postgres or SQLite) | [`db/`](db/) and embedded SQLite migrations |

One typed contract per seam. Change `contracts/` first, regenerate `gen/`, then update the
consumers. The node protocol is the exception: its Go and Rust types are hand-maintained and pinned
to the JSON Schema by conformance tests on both sides.

## Status

The operator console, Tor-only node link, hash-anchored binary integrity, and the durable build
history mirror are implemented. The remote operator transport over WireGuard (ADR 0007) is
deferred. Releases are tagged from `main` after `just check-all`, the image build, and the
compose smoke test.

## Documentation and contribution

[`CONTRIBUTING.md`](CONTRIBUTING.md) covers bootstrap, the gate recipes, generated code, database
and migration rules, and the testing strategy. [`AGENTS.md`](AGENTS.md) is the short map for coding
agents. Prose style (present tense, no em-dashes) is enforced by the pre-commit hook and described
in the `writing-docs` skill.

## License

MIT. See [`LICENSE`](LICENSE).
