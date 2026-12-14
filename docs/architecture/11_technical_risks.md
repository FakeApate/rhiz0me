# Risks and Technical Debts

**Status:** stale

Known risks and debts, with the design they diverge from and how to close them. The architecture
docs are the target shape; the items below are where the implementation or the operational
picture trails it.

## Technical debt

| Item | Detail | Closing it |
|------|--------|-----------|
| Build log text is ephemeral | A mint `Job` and its live log live only in the `Factory`'s memory. Text streams to the operator and is not persisted; the durable summary is mirrored by the Monitor. | None needed; persist log text only if post-mortem diagnosis of a lost build becomes load-bearing. |
| Build mirror is poll-based | The Monitor syncs summaries each `MONITOR_SYNC_INTERVAL` (default 30s). A job that finishes after the last poll but before a Factory restart is absent from the mirror. | Lower the interval, or add a Factory push stream for job summaries. |
| Single build worker | One worker serializes builds, because the node crate shares one Cargo target directory and concurrent builds would race on key material and artifacts. It caps mint throughput. | Isolate per-build target directories, then run a bounded worker pool. |
| Factory job state is in memory | A Factory restart drops in-flight jobs and the job list. The Monitor re-mints on demand; mirrored summaries survive. | Persist jobs in the trust DB if mid-build recovery becomes load-bearing. |

## Risks

| Risk | Detail | Mitigation |
|------|--------|-----------|
| Slow subscriber event loss | The pub/sub fan-out drops an event to a saturated subscriber rather than stall the producer. A build log line can be lost; a roster delta is recovered by the periodic reconcile. | Keep the reconcile as the backstop for every stream that must not lose state. Build logs are diagnostic. |
| Revoke is not a kill | `DeleteNode` marks the node revoked and adds a revocation marker that makes the `Tor Client` drop its credential; it does not stop the process on the host. The node stays reachable to a holder of a copy of the credential. | Documented boundary: revoke means stop operating the node. Stopping the process is an out-of-band host action. |
| Operator seam is unauthenticated | Inside the private network, Connect to the Factory and Monitor carries no transport authentication. Any peer on that network can drive the control plane. | Bind services to loopback in compose.|
