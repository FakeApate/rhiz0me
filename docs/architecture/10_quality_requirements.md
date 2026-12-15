# Quality Requirements

**Status:** authoritative

## Quality Requirements Overview

This chapter refines the [quality goals](01_introduction_and_goals.md#quality-goals) into
scenarios concrete enough to test a design against. The goals, in priority order, are
confidentiality of the control plane, integrity and authenticity, operational resilience, a
small and hardened node, and operability.

**Confidentiality note.** The control plane has two boundaries. The node boundary is Tor client
authorization: a node answers only a holder of its credential. The operator boundary is the
private network that carries Connect to the Factory and Monitor; the remote WireGuard transport
(ADR 0007) is deferred and the operator runs inside that network today. The scenarios below
state the boundary, not the deferred implementation.

```mermaid
flowchart TD
  Q["Rhiz0me quality"] --> C["Confidentiality"]
  Q --> I["Integrity"]
  Q --> R["Resilience"]
  Q --> N["Small, hardened node"]
  Q --> O["Operability"]
  C --> C1["Restricted discovery"]
  C --> C2["Credential confinement"]
  I --> I1["Tamper rejection"]
  I --> I2["Hash-anchored binary"]
  I --> I3["Revoked node not served"]
  R --> R1["Factory or Tor outage tolerated"]
  R --> R2["Fail closed on contract skew"]
  R --> R3["Durable build history"]
  N --> N1["No node-side gRPC runtime"]
  O --> O1["Live status pushed, not polled"]
  O --> O2["One console for the estate"]
```

## Quality Scenarios

| # | Quality | Stimulus | Expected response |
|---|---------|----------|-------------------|
| C1 | Confidentiality | A party knows a `Node`'s `.onion` address but not its client-auth credential and tries to connect. | The node's descriptor is encrypted to its one client-auth key, so the party cannot learn the introduction points; no rendezvous happens and the control plane never answers. |
| C2 | Confidentiality | The `Monitor` is compromised. | It holds no Tor client-auth credential and no signing key. A compromised `Factory` cannot read a deposited Tor credential back (write-only deposit). |
| C3 | Confidentiality | A service is proxied through a node to an upstream on the node's host. | The onion client-auth boundary stays at the node; the upstream sees the node's connection, not the onion address or the operator. |
| I1 | Integrity | A `Node`'s on-host manifest or binary no longer matches its `Trust DB` anchor. | The `Factory` omits the node from the seam (a single-node `GetNode` fails with `FailedPrecondition`); the tampered node never reaches the `Monitor`. |
| I2 | Integrity | The Trust DB certifies a manifest whose binary digest does not match the artifact. | The Factory rejects the artifact on download; the Monitor never mirrors a certified node whose bytes disagree. |
| I3 | Integrity | The operator requests the artifact of a revoked node. | `DownloadArtifact` fails with `FailedPrecondition`; the offline `nodes download` checks the revoked status and both digests before writing the binary. |
| R1 | Resilience | The `Factory` or the Tor network is unreachable. | The `Monitor` keeps serving its cached roster, watching known nodes, and serving the mirrored build history; only new-node discovery and new builds pause. |
| R2 | Resilience | The `Factory` advertises a contract major the `Monitor` does not understand. | The `Monitor` rejects the record rather than misinterpret it (fail closed); the shared major lives in one place, `services/contract`. |
| R3 | Resilience | The `Factory` restarts while the operator is reading build history. | Summaries mirrored up to the last sync survive in the `config` DB and keep serving; in-flight and post-sync jobs are absent until re-minted. |
| R4 | Resilience | A node restarts and loses its RAM-only config. | The next successful probe is diffed against desired config and re-pushes it; the node converges without operator action. |
| N1 | Small node | A new field crosses the `Monitor`-to-`Node` link. | It is carried as JSON over Tor; the node gains no gRPC or extra serialization runtime. |
| N2 | Small node | A node runs with no ports configured. | The control surface is health, inventory, config push, and the proxy; no background loop, no disk writes, no payload slot. |
| O1 | Operability | A `Node`'s reachability or the roster changes. | The `Operator` view updates from a pushed event stream (`WatchTelemetry`, `WatchRoster`), not a poll loop. |
| O2 | Operability | The operator changes a node's port map. | The Monitor writes desired config, pushes it over Tor when the node answers, and the estate view shows pending then applied without a manual refresh. |
