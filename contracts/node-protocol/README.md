# Node protocol (JSON over Tor)

The `Monitor` reaches each `Node` over Tor with JSON, not gRPC, to keep the node small
([ADR 0003](../../docs/decisions/0003-json-over-tor-for-node-link.md)). The Rust node and the
Go monitor share these message shapes by convention; there is no code generator across the two
languages.

`messages.schema.json` is the single written source of that convention: the `NodeConfig`
config-push body, the `HealthResponse` health snapshot, and the `HostInventory` the node
serves on `/inventory`. The node's `wire::` types and the monitor's `internal/gen` types are hand-maintained
to match it.

## Conformance

Both sides assert the schema in tests:

- Rust: `node/src/main_tests.rs` serializes a fully populated value of every wire type and
  compares its property set to the schema's.
- Go: `services/monitor/internal/model/schema_test.go` does the same for the monitor's
  projection types.

Add a field in four places in one change: the schema, the Rust type, the Go type, and both
tests. Rust uses `deny_unknown_fields` on `NodeConfig`, so an unexpected field is rejected rather
than ignored.

## Endpoints

The node serves these on the onion's management port 80, under the node's UUID:

| Method | Path | Body | Response |
|--------|------|------|----------|
| GET | `/<id>` | none | `HealthResponse` |
| POST | `/<id>` | `NodeConfig` | the persisted `NodeConfig` |
| GET | `/<id>/inventory` | none | `HostInventory` |

The management port is never a `ports` key. Every other onion virtual port is a proxy into the
node's `ports` map.

## Delivery semantics

The link runs over Tor, where circuits build slowly and drop often. The `Monitor` drives every
exchange; the `Node` pushes nothing.

- **Config push (`POST /<id>`)** is an idempotent full-state replace. Convergence is confirmed by
  the next health read-back of the echoed `ports`. The Monitor persists the
  desired config and re-applies it on every successful probe, so a restart heals within one
  probe interval.
- **Health (`GET /<id>`)** is a read-only snapshot of the current config, host stats and onion service
  state.
- **Inventory (`GET /<id>/inventory`)** reads the host's hardware and system. The Monitor requests
  it when the operator asks and does not store it.

## Health response

`GET /<id>` returns the node's current config (`ports`), the OS user the process runs as (its
numeric id until the node knows the name), `stats`, the host values that change, and
`onion_status`. The config half round-trips through `POST`.

`onion_status` is how the node's Tor library rates its onion service: `running` when its
introduction points and descriptor are good, `degraded_*`, `recovering` or `broken` when they are
not. It explains a slow or flaky node. `bootstrapping` also shows for a moment each time the node
uploads a new descriptor, and it stays reachable then. A node that cannot be reached cannot report
its state.

## Absent values

A value the host cannot supply is left out of `stats` and of the inventory. It is never `0`,
`null` or an empty string. Windows has no load average, a virtual machine may have no temperature
sensor, and reading a mainboard serial number may need privileges the node does not have.
`cpu_used_pct` compares two samples, so the first health response after a start leaves it out.

The facts cover hardware and the system only. User accounts, processes, the host name and IP
addresses are not reported.

## Proxy targets

Every other onion virtual port is a proxy target. A target value is either `host:port` (raw TCP
splice) or `http://host:port` (HTTP forward with a rewritten `Host` header, WebSocket upgrades
tunnelled). Port 80 is the management port and cannot be mapped.
