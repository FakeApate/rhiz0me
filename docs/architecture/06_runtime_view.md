# Runtime View

**Status:** authoritative

The scenarios below show how the building blocks interact. The sources state the interactions
but not a lock-step order; the orderings here are derived from the [architecture decisions](09_architecture_decisions.md).

## Mint and certify a node

The `Factory` builds a node binary, anchors its integrity, and deposits its credential.

```mermaid
sequenceDiagram
  actor Operator
  participant OI as Operator Interface
  participant F as Factory
  participant T as Trust DB
  participant V as Vault

  Operator->>OI: mint a node (profile, arch)
  OI->>F: MintNode (Connect)
  F-->>OI: job id + node id (build queued)
  F->>F: credgen mints onion identity and client-auth
  F->>F: cargo zigbuild compiles the node with HS_* / NODE_ID env
  F->>F: hash binary, write manifest.json, delete the embedded key files
  F->>T: certify manifest (SQL)
  F->>V: deposit <id>.auth_private (create-only), delete the local copy
  F-->>OI: WatchJob frames until succeeded
```

The deposit comes last, so a failed build or a failed certify never touches the `Vault`: the
Factory removes the node folder and nothing else is left. After a successful mint the Factory
keeps no copy of the keys: the binary embeds the identity and the client-auth public line, and
the `Vault` holds the only client-auth private line. An offline `registry nodes build` without a
vault keeps that private line in the node folder, because it is then the only copy.

The manifest binds the node id, target, profile, and binary digest. The Trust DB certifies the
manifest digest and the manifest certifies the binary by SHA-256. A later `DownloadArtifact`
re-hashes the bytes and rejects a mismatch. The offline `registry nodes download` applies the same
rules: it refuses a revoked node and any digest mismatch, and writes no file on refusal.

The operator checks again on its side. It hashes the downloaded manifest against the Trust DB
record and the binary against the manifest, and renames the temporary files into place only after
both checks pass. It refuses an existing target and never offers a revoked node for download.

## Mirror build history

The Factory retains job summaries in memory for its lifetime. The Monitor polls them and keeps
a durable copy, so the operator's build history survives a Factory restart and is readable while
the Factory is offline.

```mermaid
sequenceDiagram
  participant BM as Monitor build mirror
  participant F as Factory
  participant DB as Config DB

  loop every MONITOR_SYNC_INTERVAL
    BM->>F: ListJobs (Connect)
    F-->>BM: jobs newest first (state, started, finished, error)
    BM->>DB: UpsertBuild per job (SQL, keyed by job_id)
  end

  Note over BM,DB: timestamps come from the Factory, not the poll time
  Note over F: job list is in memory and empty after a restart
  Note over DB: the mirror is the durable history
```

The mirror does not fetch build log text. Logs stream live over `WatchJob` and are intentionally
ephemeral; the per-job summary is the durable record.

## Monitor reachability and reconcile configuration

The `Monitor` reaches a `Node` through the `Tor Client`, which holds the credential the
`Monitor` never sees. On each successful health probe the Monitor refreshes the observed config
and host telemetry, and reconciles any pending desired config.

```mermaid
sequenceDiagram
  participant M as Monitor prober
  participant C as Config DB
  participant TC as Tor Client
  participant K as Vault
  participant N as Node

  M->>TC: reach node (JSON over Tor)
  TC->>K: read client-auth credential (read-only)
  TC->>N: GET /<id> health check
  N-->>TC: config + host stats (uptime, CPU, load, memory, temperatures) + onion service state
  TC-->>M: response
  M->>C: cache observed config, host telemetry, and health sample
  M->>C: read desired config (SQL)
  alt desired config differs from observed
    M->>TC: POST /<id> push desired config
    TC->>N: config push (full-state replace)
    N-->>TC: 200 + current config
    TC-->>M: result
    M->>C: record converged config
  end
```

A node that rejects the pushed config (a bad target) is recorded with `last_error` and skipped
until the operator edits the intent. An unreachable node leaves the intent pending and is
retried on the next probe. The prober does not read `GET /<id>/inventory`; the Monitor fetches
the hardware inventory when the operator calls `GetInventory` and does not store it. The desired
config carries only `ports`; a field the node does not know is rejected by `deny_unknown_fields`.

## Proxy a service

Every onion virtual port other than 80 is a proxy entry. The node maps the incoming stream
through the `ports` table and splices it to the upstream, or terminates HTTP for an `http://`
target and forwards the request with a rewritten `Host` header.

```mermaid
sequenceDiagram
  actor Client
  participant TC as Tor Client
  participant N as Node
  participant U as Upstream

  Client->>TC: connect to <node>.onion:<vport>
  TC->>N: onion stream on <vport>
  N->>N: look up <vport> in config.ports
  alt target is host:port
    N->>U: raw TCP splice
  else target is http://host:port
    N->>U: HTTP request, Host rewritten
    U-->>N: response (upgrade tunnelled)
  end
  N-->>TC: bytes back
  TC-->>Client: bytes back
```

Port 80 is the management port and is never a proxy key. A request on a port with no mapping
closes immediately.

## Operator reads estate status

The `Operator` works through the `Operator Interface`, the `operatorctl` CLI or the
terminal UI, in one Go binary. It reaches the Monitor over Connect and receives pushed state;
the TUI re-reads the in-process model rather than polling the Monitor.

```mermaid
sequenceDiagram
  actor Operator
  participant OI as Operator Interface
  participant M as Monitor
  participant D as Config DB

  Operator->>OI: open estate status (CLI or TUI)
  OI->>M: WatchRoster / WatchTelemetry / WatchEvents (Connect streams)
  M->>D: read node records, samples, events (SQL)
  D-->>M: data
  M-->>OI: snapshot, then live frames per change or probe
  OI-->>Operator: estate view (live-updated)
```

In the TUI the Monitor pushes the roster live, the focused node refreshes every 5 s, and the
Factory sync status polls every 30 s. `operatorctl monitor watch --json` is the non-interactive
snapshot stream.

## Revoke a node

A revoke is a soft delete: the record stays in the roster with `lifecycle=revoked`, the Factory
adds a `<id>.revoked` marker to the `Vault`, and the prober stops dialing it. The Factory never
deletes from the `Vault`; the `Tor Client` watcher drops the credential of every marked node and
never loads it again. A failed marker write is reported to the operator as an error.

```mermaid
sequenceDiagram
  actor Operator
  participant OI as Operator Interface
  participant F as Factory
  participant T as Trust DB
  participant V as Vault
  participant TC as Tor Client
  participant M as Monitor

  Operator->>OI: revoke node
  OI->>F: DeleteNode
  F->>T: lifecycle = revoked, revoked_at set
  F-->>M: WatchNodes UPDATED (or next ListNodes)
  F->>V: add <id>.revoked (create-only)
  V-->>TC: watcher sees the marker
  TC->>TC: ONION_CLIENT_AUTH_REMOVE
  M->>M: roster delta UPDATED, audit event node_revoked
  Note over M: probes skip revoked nodes
```

The credential file itself stays in the `Vault` next to its marker. The node keeps running and
its onion service stays up. A holder of a copy of the credential can
still read the node's health and push config. Revoke means "stop operating", not "kill the
process"; the remaining authority is only what the embedded identity and client-auth grant.
A revoked node's artifacts can no longer be downloaded.
