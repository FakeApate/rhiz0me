# Architecture Decisions

**Status:** authoritative

The architecture decisions are recorded as ADRs in [`decisions/`](../decisions/). Each ADR
states one decision and its status, nothing else. Context, design, and trade-offs live in the
other chapters; the [solution strategy](04_solution_strategy.md) summarizes the strategy these
decisions form.

| ADR | Decision | Status |
|-----|----------|--------|
| [0001](../decisions/0001-decentralized-access-via-tor-onion-services.md) | Decentralized access via Tor v3 onion services | accepted |
| [0002](../decisions/0002-grpc-for-service-seams.md) | gRPC for service-to-service seams | accepted |
| [0003](../decisions/0003-json-over-tor-for-node-link.md) | JSON over Tor for the node link | accepted |
| [0004](../decisions/0004-one-shared-postgres.md) | One shared Postgres for the Factory and Monitor | accepted |
| [0005](../decisions/0005-hash-anchored-integrity.md) | Hash-anchored integrity | accepted |
| [0006](../decisions/0006-write-only-credential-deposit.md) | Write-only credential deposit | accepted |
| [0007](../decisions/0007-remote-operator-over-wireguard.md) | Remote operator over WireGuard, co-located host | deferred |
| [0008](../decisions/0008-durable-build-history-mirror.md) | Durable build history mirror | accepted |
| [0009](../decisions/0009-operator-mtls-with-minted-identity.md) | Operator mTLS with a Factory-minted identity | accepted |
| [0010](../decisions/0010-sysinfo-for-host-information.md) | sysinfo for host information | accepted |
| [0011](../decisions/0011-sensor-opacity-on-a-compromised-host.md) | Sensor opacity on a compromised host | accepted |
