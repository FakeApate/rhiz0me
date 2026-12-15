# Risks and Technical Debts

**Status:** authoritative

Known risks and debts, with the design they diverge from and how to close them. The architecture
docs are the target shape; the items below are where the implementation or the operational
picture trails it.

## Technical debt

| Item | Detail | Closing it |
|------|--------|-----------|
| Build log text is ephemeral | A mint `Job` and its live log live only in the `Factory`'s memory. Text streams to the operator and is not persisted; the durable summary is mirrored by the Monitor. | None needed; persist log text only if post-mortem diagnosis of a lost build becomes load-bearing. |
| Build mirror is poll-based | The Monitor syncs summaries each `MONITOR_SYNC_INTERVAL` (default 30s). A job that finishes after the last poll but before a Factory restart is absent from the mirror. | Lower the interval, or add a Factory push stream for job summaries. |
| Build history grows without limit | The `builds` table has no pruning policy. | Add a retention limit when the table size matters. |
| Single build worker | One worker serializes builds, because the node crate shares one Cargo target directory and concurrent builds would race on key material and artifacts. It caps mint throughput. | Isolate per-build target directories, then run a bounded worker pool. |
| Factory job state is in memory | A Factory restart drops in-flight jobs and the job list. The Monitor re-mints on demand; mirrored summaries survive. | Persist jobs in the trust DB if mid-build recovery becomes load-bearing. |
| Event history pages in full | The operator console pages the whole event history on each (re)connect. | Add a newest-first `ListEvents` page when the history grows large. |
| Node TLS provider is ring | The node installs rustls' ring provider for the Tor link TLS. rustls deprecates it because it lacks post-quantum key exchange. Circuit crypto is Tor's own and is unaffected. | Move to aws-lc-rs once prod builds are shown to keep scrubbing source paths on both targets. |

## Risks

| Risk | Detail | Mitigation |
|------|--------|-----------|
| Slow subscriber event loss | The pub/sub fan-out drops an event to a saturated subscriber rather than stall the producer. A build log line can be lost; a roster delta is recovered by the periodic reconcile. | Keep the reconcile as the backstop for every stream that must not lose state. Build logs are diagnostic. |
| Revoke is not a kill | `DeleteNode` marks the node revoked, refuses further artifact downloads, and adds a revocation marker that makes the `Tor Client` drop its credential; it does not stop the process on the host. The node stays reachable to a holder of a copy of the credential. | Documented boundary: revoke means stop operating the node. Stopping the process is an out-of-band host action. |
| Operator binary is the credential | A minted `operatorctl` embeds its private key (ADR 0009). A copied binary is a working client until revoked, and the seam does not authenticate the person. | `registry operators revoke <name>` cuts live connections within 5 seconds. Compose publishes the ports on loopback only. A person login layer is later work. |
| Node announced before its credential | A mint publishes `NodeAdded` before it deposits the Tor credential, so the Monitor can probe a node the `Tor Client` cannot reach yet. | The first probes fail and the next ones succeed. Deposit before publishing if the transient failure shows in the estate view. |
