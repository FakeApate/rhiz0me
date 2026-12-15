# Building Block View

**Status:** authoritative

## Whitebox Overall System

The system is one trusted host plus the operator's machine. The `Operator` drives everything
through the `Operator Interface`, which reaches the host over Connect on pinned mutual TLS 1.3
([ADR 0009](../decisions/0009-operator-mtls-with-minted-identity.md)). On the host, the `Factory` builds and certifies node
binaries, the `Monitor` mirrors the estate and pushes configuration, `Tor Client` makes the
client-authed onion connections, and the `Datastore` holds shared state. The `Node` is external
and appears in the [context view](03_context_and_scope.md).

```mermaid
flowchart LR
  Operator(["Operator"])

  subgraph operator_machine["Operator machine"]
    OpInterface["Operator Interface\n(operatorctl CLI / TUI,\none Go binary)"]
  end

  subgraph host["Trusted host (one compose stack)"]
    Factory["Factory"]
    Monitor["Monitor"]
    TorClient["Tor Client"]
    Vault[("Vault\nTor client-auth")]
    subgraph Datastore["Datastore (shared Postgres)"]
      TrustDB[("trust DB\nnodes, audit")]
      ConfigDB[("config DB\nroster, health, config,\nbuilds, events")]
    end
  end

  subgraph remote["Remote host (one per node)"]
    Node["Node\n(onion service)"]
  end

  Operator --> OpInterface
  OpInterface -->|"Connect / factory.v1"| Factory
  OpInterface -->|"Connect / monitor.v1"| Monitor
  Monitor -->|"Connect / factory.v1"| Factory
  Factory -->|SQL| TrustDB
  Monitor -->|SQL| ConfigDB
  Factory -->|"write-only"| Vault
  Vault -->|"read-only"| TorClient
  Monitor --> TorClient
  TorClient -->|"JSON over Tor"| Node
```

**Confidentiality boundary:** pinned mutual TLS on every `Factory` and `Monitor` listener. Only a
binary whose public key is listed (an operator minted by the `Factory`, or the `Monitor`) completes
a handshake. The compose stack also binds both services to host loopback.

### Contained building blocks

| Name | Responsibility |
|------|----------------|
| `Operator Interface` | One Go binary: `operatorctl` (CLI, with arguments) and a Bubble Tea v2 terminal UI (no arguments). Speaks Connect to the `Factory` (`factory.v1`) and the `Monitor` (`monitor.v1`) over one shared client package. |
| `Factory` | Mints and certifies node binaries, and mints operator binaries with an embedded identity (`registry operators mint`, offline CLI). Keeps the `operators` pin list. Writes each node's Tor client-auth credential to the `Vault` (write-only). Records provisioning records and the audit trail in the `trust` DB. |
| `Monitor` | Mirrors the Factory roster, probes each node over Tor, reconciles desired config, mirrors Factory build summaries into the `config` DB, and serves `monitor.v1`. |
| `Tor Client` | C Tor daemon. A watcher reads the client-auth credentials and revocation markers from the `Vault` (read-only), loads every credential without a marker over the control socket, and Tor exposes a SOCKS5 proxy to the `Monitor`. |
| `Vault` | Holds each node's Tor client-auth credential. One-way deposit: `Factory` write-only, `Tor Client` read-only. The `Monitor` does not mount it. |
| `Datastore` | One Postgres instance, applied by `rhiz0me-migrate`. The `Factory` uses the `trust` database; the `Monitor` uses the `config` database. Both stores are dual-backend (SQLite fallback, Postgres via pgx). |

### Important interfaces

| Seam | Protocol |
|------|----------|
| `Operator Interface` to `Factory` | Connect, `factory.v1`, over pinned mTLS |
| `Operator Interface` to `Monitor` | Connect, `monitor.v1`, over pinned mTLS |
| `Monitor` to `Factory` | Connect, `factory.v1` (roster and jobs), over pinned mTLS |
| `Factory`, `Monitor` to `Datastore` | SQL (`trust` and `config` databases) |
| `Factory` to `Vault` | create-only files: `<id>.auth_private` at mint, `<id>.revoked` at revoke |
| `Vault` to `Tor Client` | read-only file read |
| `Tor Client` to `Node` | JSON over Tor (client-authed v3 onion) |

## Level 2

### White Box: Operator Interface

One Go binary at `operator/main.go`. With arguments it runs `operatorctl`, the cobra CLI. With
no arguments, or with `monitor watch` on a terminal, it starts the terminal UI
(`operator/internal/tui`). Both paths share the same `operator/client/` Connect wrapper.

The CLI groups commands by plane: `nodes` (mint, inspect, revoke, download, build) talks to
`factory.v1`; `monitor` (ls, inspect, status, watch, config, sysinfo, inventory, events, builds) talks to
`monitor.v1`. The TUI reaches the same Monitor seam through a live read-model (`operator/console/`).

```mermaid
flowchart LR
  subgraph OpInterface["Operator Interface (one Go binary)"]
    CLI["operatorctl\n(cobra CLI)"]
    TUI["Bubble Tea v2 terminal UI\n(operator/internal/tui)"]
    Console["console.Core\n(live read-model)"]
    Client["operator/client\n(Connect wrapper)"]
    CLI --> Client
    TUI --> Console
    Console --> Client
  end
  Client -->|"Connect / factory.v1"| Factory["Factory"]
  Client -->|"Connect / monitor.v1"| Monitor["Monitor"]
```

`monitor.v1` is the only operator-facing control and read seam on the `Monitor`:
`ListNodes`, `GetNode`, `GetSyncStatus`, `ListEvents`, `ListBuilds`, `WatchTelemetry`,
`WatchRoster`, `WatchEvents`, `GetConfig`, `PushConfig`, `GetSysInfo`, `GetInventory`. The Monitor serves no
REST or WebSocket surface and no HTML.

### White Box: Datastore

One shared Postgres instance containing two databases, each owned by a separate service role.
`rhiz0me-migrate` applies the schemas from `db/{trust,config}/migrations` before the services start.
The SQLite fallback holds the same Monitor schema in a single file (`MONITOR_DB`, default
`monitor.db`) and the Factory trust schema in `RHIZ0ME_DB` (default `rhiz0me.db`).

```mermaid
flowchart LR
  Factory["Factory"] -->|SQL| TrustDB
  Monitor["Monitor"] -->|SQL| ConfigDB
  subgraph Datastore["Datastore (shared Postgres)"]
    subgraph TrustDB["trust DB (role: factory)"]
      T1[("nodes")]
      T2[("audit")]
    end
    subgraph ConfigDB["config DB (role: monitor)"]
      C1[("nodes / sync_state")]
      C2[("health_samples")]
      C3[("node_config / node_desired_config")]
      C4[("node_sysinfo")]
      C5[("events / builds")]
    end
  end
```

Build-log text is ephemeral: it streams live from the `Factory` during a build and is not
persisted. The `builds` table mirrors the Factory's durable job summary (state, timestamps,
error) through the build mirror. The `Factory` keeps its audit trail in the trust DB `audit`
table; the `Monitor` records audit events in the config DB `events` table.

### White Box: Factory

```mermaid
flowchart LR
  API["factory.v1 handler\n(Connect)"] --> Jobs["jobManager\n(single build worker)"]
  Jobs --> Builder["builder.Build\n(credgen + cargo zigbuild)"]
  Builder --> Credgen["credgen\n(key minter)"]
  Builder --> Cargo["cargo\n(musl node binary)"]
  Builder --> Provenance["manifest.json\n+ binary digest"]
  Provenance --> TrustStore[("trust DB")]
  Builder --> Vault[("Vault\nTor client-auth")]
  API --> Hub["NodeHub\n(WatchNodes fan-out)"]
```

- `registry` exposes `factory.v1` over Connect. It is the only client-facing Factory binary.
- The builder runs one job at a time, because every build shares one Cargo target directory.
  `MintNode` enqueues and returns; `WatchJob` replays the current state and log, then streams
  live frames until a terminal state.
- The manifest binds the node id, target, profile, and binary digest. The Trust DB certifies the
  manifest digest; the manifest certifies the binary; the binary carries no self-signature.

### White Box: Monitor

```mermaid
flowchart LR
  subgraph Monitor["Monitor process"]
    Sync["roster syncer\n(Run + Watch)"]
    BuildMirror["build mirror\n(poll factory.v1.ListJobs)"]
    Prober["prober\n(health + reconcile)"]
    Gateway["monitor.v1 gateway\n(Connect + streams)"]
    Hubs["telemetry, event and roster hubs\n(pub/sub fan-out)"]
    RegClient["registry client\n(factory.v1)"]
    TorC["Tor client\n(SOCKS5 package)"]
  end
  Sync --> RegClient
  BuildMirror --> RegClient
  Prober --> TorC
  Gateway --> TorC
  Sync --> Store[("config store")]
  BuildMirror --> Store
  Prober --> Store
  Gateway --> Store
  Prober --> Hubs
  Sync --> Hubs
  Gateway --> Hubs
```

- The roster syncer mirrors the Factory roster into the local store, with `WatchNodes` as the
  push path and a periodic `ListNodes` as the lazy backstop. When the Factory is unreachable the
  cached roster keeps serving; only new-node discovery pauses.
- The build mirror polls `ListJobs` on the sync interval and upserts summaries into `builds`.
- The prober polls each mirrored node's health over Tor, records a sample, caches config and
  sysinfo, and reconciles drifted desired config. It skips revoked nodes.
- The gateway serves `monitor.v1` from the local store and the live hubs. It does not call the
  Factory; `GetSyncStatus` reports the roster syncer's last result. It holds no credential or key
  from the node link.

### White Box: Node

```mermaid
flowchart LR
  subgraph NodeProc["Node process"]
    Onion["Onion service\n(Tor v3, restricted discovery)"]
    Router["axum control router\nGET/POST /<id>,\n/<id>/inventory"]
    Host["Host facts\n(sysinfo + one backend per OS)"]
    Config["Config\n(RwLock, RAM)"]
    Proxy["Port proxy\n(raw splice / HTTP Host rewrite)"]
  end
  Onion --> Router
  Router --> Config
  Router --> Host
  Config --> Proxy
  Onion --> Proxy
```

- The onion service accepts the control router on port 80 (`MGMT_PORT`). Every other onion
  virtual port is a proxy target from `ports`.
- The host module returns typed facts. The `sysinfo` crate supplies them on every platform, and
  the build target selects the backend for what the crate does not cover.
- The node keeps no state on disk. Config lives in RAM, and Tor state and cache live in an
  ephemeral runtime directory recreated on start. The `Monitor` re-pushes desired config after a
  restart.

## Credential flows

```mermaid
flowchart LR
  Credgen["credgen\n(mint node keys)"] --> Builder["builder"]
  Builder --> TorVault[("Vault\nTor client-auth")]
  Builder --> Binary["node binary\n(embedded identity)"]
  TorVault -->|"read-only"| TorClient["Tor Client"]
  TorClient -->|"client-authed onion link"| Binary
```

- The node binary embeds the expanded onion identity and the client-auth **public** line.
- The Tor client-auth **private** line lives only in the `Vault`, read-only by the `Tor Client`.
- `keyfmt` is the single source of truth for each format, and `credgen` writes both.
