# Node protocol (JSON over Tor)

The `Monitor` reaches each `Node` over Tor with JSON, not gRPC, to keep the node small
([ADR 0003](../../docs/decisions/0003-json-over-tor-for-node-link.md)). The Rust node and the
Go monitor share these message shapes by convention; there is no code generator across the two
languages.

`messages.schema.json` is the single written source of that convention: the `NodeConfig`
config-push body, the `HealthResponse` health snapshot, and the `HostSources` map the node serves
on `/sysinfo`. The node's `wire::` types and the monitor's `internal/gen` types are hand-maintained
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
| GET | `/<id>/sysinfo` | none | `HostSources` (path -> verbatim contents) |

The management port is never a `ports` key. Every other onion virtual port is a proxy into the
node's `ports` map.

## Delivery semantics

The link runs over Tor, where circuits build slowly and drop often. The `Monitor` drives every
exchange; the `Node` pushes nothing.

- **Config push (`POST /<id>`)** is an idempotent full-state replace. Convergence is confirmed by
  the next health read-back of the echoed `ports` and `inventory`. The Monitor persists the
  desired config and re-applies it on every successful probe, so a restart heals within one
  probe interval.
- **Health (`GET /<id>`)** is a read-only snapshot of the current config plus host telemetry.
- **Sysinfo (`GET /<id>/sysinfo`)** returns the configured inventory sources verbatim. The
  Monitor reads it only when the inventory list is non-empty.

## Health response

`GET /<id>` returns the node's current config (`ports`, `inventory`), the OS user the process runs
as, and a snapshot of the cheap host sources (`/proc/uptime`, `/proc/loadavg`, `/proc/meminfo`).
The config half round-trips through `POST`.

## Proxy targets

Every other onion virtual port is a proxy target. A target value is either `host:port` (raw TCP
splice) or `http://host:port` (HTTP forward with a rewritten `Host` header, WebSocket upgrades
tunnelled). Port 80 is the management port and cannot be mapped.
