# Glossary

**Status:** authoritative

| Term | Definition |
|------|------------|
| `Rhiz0me` | The system. Mints, certifies, and monitors hardened agents (`Node`s) that run as Tor v3 onion services, driven by one `Operator`. |
| `Estate` | The set of nodes one operator owns and drives. The collective noun for the managed units; replaces "fleet" throughout the code and docs. |
| `Node` | A hardened agent on a remote host, compiled with a pre-minted identity and run as a Tor v3 onion service. The unit the system mints and monitors. External to the trusted host. |
| `Operator` | The human who drives the system through the `Operator Interface`. |
| `Operator Interface` | One Go binary (`operator/main.go`): `operatorctl` when run with arguments (CLI) and the Bubble Tea terminal UI (TUI) when run without. Speaks Connect to `factory.v1` and `monitor.v1`. |
| `Factory` | Service that builds and certifies each `Node` binary and deposits the per-node Tor credential. |
| `Monitor` | Service that mirrors the roster and build history, tracks `Node` reachability, and pushes configuration. |
| `Tor Client` | C Tor daemon that makes the client-authed onion connections to a `Node`, reading the credential from the `Vault`; exposes SOCKS5 to the `Monitor`. |
| `Vault` | Shared directory holding each `Node`'s Tor client-auth credential (`<id>.auth_private`). The `Factory` writes it; the `Tor Client` reads it; the `Monitor` does not mount it. |
| `Datastore` | The shared persistence on the trusted host: `Trust DB` (Factory, role `factory`) and `Config DB` (Monitor, role `monitor`). Applied by `rhiz0me-migrate`. Both stores are dual-backend (SQLite fallback, Postgres via pgx). |
| `Trust DB` | The `Factory`'s Postgres database (`trust` schema). Holds the certified `nodes` and the `audit` trail. |
| `Config DB` | The `Monitor`'s Postgres database (`config` schema). Holds the mirrored `nodes`, `sync_state`, `health_samples`, `node_config`, `node_desired_config`, `node_sysinfo`, `events`, and `builds`. |
| `Build mirror` | The Monitor loop that polls `factory.v1.ListJobs` and upserts durable summaries into `builds`. The Factory stays the live source; the mirror outlives it. |
| `WireGuard` | The intended remote-operator transport between the operator machine and the trusted host, providing mutual authentication and encryption. Deferred; the operator runs inside the private network today (ADR 0007). |
| Onion service (hidden service v3) | A Tor v3 service reachable only through the Tor network at a `.onion` address. A `Node` runs as one. |
| Client-auth | Tor v3 client authorization. Restricts discovery of a `Node`'s onion service to the holder of the matching credential. |
| Pre-minted identity | A `Node`'s onion identity, compiled into the binary so its `.onion` address is known before it ships. |
| Build manifest | The `Factory`'s description of a `Node` build (`manifest.json`) that the `Trust DB` certifies and that in turn certifies the binary by SHA-256. |
| Hash-anchored integrity | The chain where the `Trust DB` certifies the build manifest and the manifest certifies the binary by digest; any mismatch is rejected. |
| `keyfmt` | The Rust crate that owns the onion identity serialization, the client-auth `descriptor:x25519` encoding, and the `.onion` derivation. Shared by `node` and `credgen`. |
| `credgen` | The Rust minter. Writes the onion identity, client-auth keypair, and onion address for one node. |
| `gRPC` / Connect | The typed contract protocol for service-to-service seams. Connect is the HTTP implementation; the contracts are protobuf (`factory.v1`, `monitor.v1`). |
| JSON over Tor | The `Tor Client` to `Node` protocol. Keeps the node small, with no extra serialization runtime. |
| Host stats | The host values that change (uptime, CPU use, load average, memory, swap, temperatures), carried by every health response. A value the host cannot supply is absent. |
| Hardware inventory | The host values that rarely change (operating system, CPU, memory size, mainboard, product, disks, network interfaces), read on demand. |
| Config push | A full-state replace of `NodeConfig` (`ports`) to the node, written by `PushConfig` and reconciled by the prober. The node rejects unknown fields. |
| Port proxy | The node capability that maps an onion virtual port to an upstream `host:port` (raw TCP splice) or an `http://host:port` (HTTP forward with a rewritten `Host` header, WebSocket upgrades tunnelled). |
| Management port | Virtual port 80 on the onion service. It carries the JSON control plane and is never a valid `ports` key. |
| `rhiz0me-migrate` | One-shot migrator (`services/cmd/migrate`) that applies `db/<database>/migrations` to Postgres. The services never self-migrate. |
| `RHIZ0ME_TEST_DB` | Throwaway Postgres DSN for the store contract tests. `just test-pg` creates a separate database per service. |
