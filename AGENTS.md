# AGENTS.md

Rhiz0me is a decentralized honeypot monitoring server. Each `Node` is a sensor on a honeypot
host the operator owns and deliberately exposes to attack, so the host is expected to be
compromised and the recorded actor controls it. The architecture under `docs/` is the
source of truth. Read [`CONTRIBUTING.md`](CONTRIBUTING.md) before changing anything; this file is
the short map for coding agents.

## Map

| Path | Language | Role |
|------|----------|------|
| `node/` | Rust | Hardened, diskless agent. Tor v3 onion service; JSON control plane; port proxy. Sibling crates `node/keyfmt` and `node/credgen` have their own `Cargo.lock` and are not workspace members. |
| `services/factory/` | Go | Registry, builder, hash-anchored Trust DB. Binary: `registry`. |
| `services/monitor/` | Go | Roster mirror, Tor prober, build mirror, `monitor.v1` gateway. Binary: `monitor`. |
| `services/cmd/migrate/` | Go | `rhiz0me-migrate`, applies `db/*/migrations`. |
| `gen/` | Go | Generated protobuf/Connect; committed; never hand-edit. |
| `operator/` | Go | `operatorctl` CLI and the terminal UI (`internal/tui`, Bubble Tea v2). |
| `contracts/` | proto, JSON Schema | The seams. Change these first. |
| `db/` | SQL | Postgres `trust` and `config` schemas and append-only migrations. |
| `deploy/` | config | Compose, Dockerfiles, Tor entrypoint, Postgres init. |
| `docs/` | Markdown | Architecture, ADRs, design notes, history. |

## Read first

1. `docs/architecture/03_context_and_scope.md` for the vocabulary.
2. `docs/architecture/05_building_block_view.md` for component seams.
3. `docs/architecture/06_runtime_view.md` for the flows you are changing.
4. The ADR that covers your seam (`docs/architecture/09_architecture_decisions.md` indexes them).

## Invariants (do not weaken)

- **Compile-time identity.** A node's onion key and client-auth public line are embedded with
  `include_bytes!` at mint. No runtime lookup, no config file, no disk.
- **Diskless node.** No persistent state: config lives in RAM and Tor state lives in an ephemeral
  runtime directory recreated on start.
- **Integrity is hash-anchored.** The Trust DB certifies the manifest; the manifest certifies the
  binary by SHA-256. The binary carries no self-signature and the Monitor holds no signing key.
- **Operator mTLS.** Every `Factory` and `Monitor` connection is TLS 1.3 with pinned Ed25519 keys.
  No plaintext mode. Each private key is read only by its owner. Operators are minted offline by
  the `Factory`, never by an RPC.
- **Credential confinement.** Tor client-auth credentials go Factory -> vault -> Tor client,
  write-only then read-only. The Monitor never mounts that vault and never holds the credential.
- **Tor is the only transport.** Every Monitor-to-node and node-to-node control flow uses the
  onion service. There is no clearnet listener, route selector, or second credential.
- **No remote execution.** A node runs only its embedded code. Its runtime inputs are config,
  the host facts its backend reads, and the sockets it proxies to. It reads no
  operator-supplied path. A node observes and proxies; it does not attack, spread, escalate
  privilege, or alter its host.
- **Sensor opacity.** A prod node is silent, carries no build fingerprint, and keeps no disk
  state, because the recorded actor controls the host. Do not add stdout, stderr, a version
  flag, a service unit, or any other host-visible marker to the prod profile (ADR 0011).
- **Contracts first.** Change `contracts/proto` and regenerate `gen/`; change
  `contracts/node-protocol/messages.schema.json` and update the hand-maintained Rust and Go types
  plus both conformance tests.
- **One contract per seam.** No REST or WebSocket surfaces on the Monitor; `monitor.v1` and
  `/healthz` only.

## Gates

Run `just check` before claiming work is done. Use `just check-all` before a release. Relevant
single recipes: `just test`, `just test-pg`, `just lint`, `just fmt-check`, `just generated-check`,
`just docker-build`.

Add a test with every behavior change. The Monitor's Postgres and SQLite stores share
`internal/storetest`; add the case there once, not in each backend. The Factory store has no shared
suite, so its cases go in each backend's test file.

## Prose

No em-dashes, present tense, terse declarative voice, rationale once. Comments explain the
non-obvious *why*; design rationale belongs in `docs/`. Every arc42 chapter has a `**Status:**`
line. An ADR states only the decision. Link every new ADR from chapter 09.
