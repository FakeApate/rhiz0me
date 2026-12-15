# Deployment View

**Status:** authoritative

## Infrastructure Level 1

Rhiz0me runs on one trusted host plus the remote hosts that carry nodes. The operator machine
reaches the trusted host over a private network. There is no third location and no shared
infrastructure.

```mermaid
flowchart TB
  subgraph op["Operator machine"]
    OI["Operator Interface<br/>(operatorctl CLI / TUI)"]
  end

  subgraph host["Trusted host (co-located, one compose stack)"]
    F["Factory<br/>(registry + builder)"]
    M["Monitor"]
    TC["Tor Client"]
    PG[("Postgres<br/>trust + config")]
    V[("Tor credential vault")]
  end

  subgraph remote["Remote hosts"]
    N1["Node"]
    N2["Node"]
  end

  OI -->|"Connect over pinned mTLS"| F
  OI -->|"Connect over pinned mTLS"| M
  F -->|SQL| PG
  M -->|SQL| PG
  F -->|"write-only"| V
  V -->|"read-only"| TC
  M --> TC
  TC -->|"JSON over Tor"| N1
  TC -->|"JSON over Tor"| N2
```

**Motivation.** The operator seam is authenticated at the application layer: every connection to
the `Factory` and `Monitor` is TLS 1.3 with a client key both sides pin (ADR 0009). The machine
layer, a WireGuard tunnel for a remote operator (ADR 0007), is deferred and is not part of the
current compose stack.

**Mapping of building blocks to infrastructure.**

| Infrastructure | Building blocks |
|----------------|-----------------|
| Operator machine | `Operator Interface` (operatorctl CLI or TUI) |
| Trusted host | `Factory`, `Monitor`, `Tor Client`, `Client-Auth Keystore`, `Datastore` |
| Remote host (one per node, many) | `Node` |

## Compose stack

`deploy/compose.yaml` defines one trusted host:

| Service | Image source | Role |
|---------|--------------|------|
| `builder` | `deploy/Dockerfile.builder` | `registry serve`: Factory API, in-process builds, Trust DB. |
| `monitor` | `deploy/Dockerfile.monitor` | Monitor daemon: roster mirror, prober, build mirror, `monitor.v1` gateway. |
| `tor-client` | `deploy/Dockerfile.tor-client` | C Tor daemon holding the client-auth credentials and exposing SOCKS5 to the monitor. |
| `postgres` | `deploy/Dockerfile.postgres` | Shared Postgres: `trust` and `config` databases with separate owner roles. |
| `migrate-trust`, `migrate-config` | `deploy/Dockerfile.migrate` | One-shot `rhiz0me-migrate` jobs that apply `db/*/migrations` before the services start. |

The operator binary runs outside the stack, on the operator machine or the trusted host. The
`builder` and `monitor` publish their addresses on host loopback (`127.0.0.1:8080`, `127.0.0.1:8090`)
for that reason.

Named volumes carry the state: `db-data` (Postgres), `tor-data` (Tor state), `vault` (Tor
client-auth credentials, shared builder -> tor-client), `factory-artifacts` (minted node
folders and operator binaries), and four key volumes (ADR 0009): `factory-key` (builder only),
`monitor-key` (monitor only), `factory-pub` (builder writes `factory.pub` and `operators`, monitor
mounts read-only), and `monitor-pub` (monitor writes `monitor.pub`, builder mounts read-only).
Each private key is mounted only into its owner.

An operator is minted against the running stack with `just mint-operator <name> [arch]`, which
execs `registry operators mint` in the `builder` container and copies
`operatorctl-<name>-linux-<arch>` and its `.sha256` to the repo root. The builder image carries
the Go toolchain and operator sources so the mint builds offline.

Images are minimal. The `monitor` and `rhiz0me-migrate` images use `distroless/static`; the `builder`
runs as the non-root `app` user and carries the Rust toolchain, `credgen`, and `registry`, because
it compiles each node at mint time. The compose file pins `user: "0:0"` on the builder, monitor,
and Postgres services for rootless `podman` development; the filesystem permissions inside the
volumes are the real boundary.

The static decomposition of these blocks is the [building block view](05_building_block_view.md).
