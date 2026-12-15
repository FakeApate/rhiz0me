# Monitor

The Monitor is the operation-plane service. It mirrors the Factory roster, watches the estate
over Tor, keeps the durable desired configuration and build history, and serves the `monitor.v1`
seam the operator reads. It is backend-only: `monitor.v1` plus `/healthz`, no HTML, no REST, no
WebSocket surface.

## Topology

```mermaid
flowchart LR
  Factory["Factory\nfactory.v1"] -->|ListNodes / WatchNodes / ListJobs| Monitor
  Monitor -->|JSON over Tor| Node["Node"]
  Operator["Operator"] -->|monitor.v1| Monitor
  Monitor --> Store[("config store\nSQLite or Postgres")]
```

Two planes, one process:

- **Trust plane.** The Monitor reads the Factory roster and job summaries over `factory.v1`. It
  holds no signing key and no Tor credential.
- **Operation plane.** The Monitor polls nodes over Tor, records reachability and host telemetry,
  reconciles desired config, and streams the estate to the operator.

The Tor link is a SOCKS5 proxy exposed by the separate `tor-client` container. The Monitor dials
`MONITOR_SOCKS5` with remote DNS, so the proxy resolves `.onion` addresses and the Monitor never
holds the client-auth credential.

## What runs

- **Roster syncer.** `ListNodes` on `MONITOR_SYNC_INTERVAL`, plus the live `WatchNodes` push
  stream, into the local roster mirror and the `WatchRoster` fan-out. When the Factory is
  unreachable the cached roster keeps serving; only new-node discovery pauses.
- **Build mirror.** `ListJobs` on the same interval into the durable `builds` table. This is the
  history the operator reads, and it outlives a Factory restart.
- **Prober.** Polls each active node's `GET /<id>` health over Tor on `MONITOR_PROBE_INTERVAL`.
  It records a health sample and RTT, caches observed config and host stats, and reconciles drifted
  desired config. Revoked nodes are skipped.
- **Gateway.** Serves `monitor.v1`: node and roster reads, `WatchTelemetry`, `WatchEvents`,
  `WatchRoster`, config push, live host stats and hardware inventory, and build history.

Host values come from the node and are untrusted: the Monitor strips control characters, shortens
text and bounds lists before it stores or serves them. A node that sends no stats stays reachable
and keeps its ports; its stats read as not available until it is minted again.

Upgrade the Monitor before minting new nodes, because a node rejects a config field it does not
know.

Desired config is durable in the Monitor. A push while the node is offline returns `pending`;
the prober applies it on the next successful probe.

## Run

From the repository root:

```sh
just build-services
go -C services run ./monitor/cmd/monitor
```

Or build the binary: `cd services && go build -o monitor ./monitor/cmd/monitor`.

Defaults: SQLite at `monitor.db`, listening on `127.0.0.1:8090`, Tor SOCKS at `127.0.0.1:9050`,
roster sync every 30s, probe every 60s, no registry (standalone). In the compose stack,
`MONITOR_REGISTRY_URL=http://builder:8080` and `MONITOR_SOCKS5=tor-client:9050`.

## Environment

| Variable | Default | Meaning |
|----------|---------|---------|
| `MONITOR_ADDR` | `127.0.0.1:8090` | Connect listen address. |
| `MONITOR_DB` | `monitor.db` | `postgres://`/`postgresql://` URL selects Postgres; otherwise a SQLite path (including `:memory:`). |
| `MONITOR_REGISTRY_URL` | unset | Factory seam base URL. Unset runs standalone with an empty roster. |
| `MONITOR_SYNC_INTERVAL` | `30s` | Roster reconcile and build-mirror period. |
| `MONITOR_PROBE_INTERVAL` | `60s` | Node health probe period. |
| `MONITOR_SOCKS5` | `127.0.0.1:9050` | Tor SOCKS5 proxy the prober dials. |

## Storage

The Monitor owns the `config` database in deployment (Postgres) and a single SQLite file in
standalone mode. Both backends implement one `store.Store` interface and share the contract tests
in `internal/store/internal/storetest`. The Monitor does not migrate Postgres at startup;
`rhiz0me-migrate` applies `db/config/migrations` before the service starts. SQLite migrations are
embedded and applied on open.

Tables: `nodes`, `sync_state`, `health_samples`, `node_config`, `node_desired_config`,
`node_sysinfo`, `events`, `builds`.

## Layout

| Package | Role |
|---------|------|
| `cmd/monitor` | Wiring: store, hubs, registry client, prober, gateway, HTTP server. |
| `internal/registry` | Facade over the Factory seam (`List`, `WatchNodes`, `ListJobs`) and the roster syncer. |
| `internal/buildsync` | Facade over the build-history mirror. |
| `internal/probe` | Facade over the Tor transport, controller, and prober. |
| `internal/gateway` | `monitor.v1` handlers, streams, and node views. |
| `internal/store` | `Store` interface, shared contracts, SQLite and Postgres backends, generated `sqlc` code. |
| `internal/hub` | Telemetry, event, and roster pub/sub. |
| `internal/model` | Boundary types, and the cleaning and bounding of a node's host values. |
| `internal/gen` | Hand-maintained Go projection of the node protocol. |

See [`docs/architecture/05_building_block_view.md`](../../docs/architecture/05_building_block_view.md)
and [`06_runtime_view.md`](../../docs/architecture/06_runtime_view.md).
