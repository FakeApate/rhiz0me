# Solution Strategy

**Status:** authoritative

The fundamental decisions that shape Rhiz0me. Each links to its ADR in
[`decisions/`](../decisions/); [chapter 9](09_architecture_decisions.md) indexes them all.

- **Decentralized access.** `Node`s are Tor v3 onion services with a pre-minted identity and a
  client-auth discovery restriction, so the estate needs no central control plane and a node is
  undiscoverable without its credential
  ([0001](../decisions/0001-decentralized-access-via-tor-onion-services.md)).
- **Transport.** The service seams use Connect with one typed protobuf contract per service
  ([0002](../decisions/0002-grpc-for-service-seams.md)); the `Monitor`-to-`Node` link uses
  JSON over Tor to keep the node small
  ([0003](../decisions/0003-json-over-tor-for-node-link.md)). Tor is the only node link
  ([0001](../decisions/0001-decentralized-access-via-tor-onion-services.md)).
- **Persistence.** One Postgres backs the `Factory` (`trust` database) and `Monitor` (`config`
  database). The Monitor keeps the roster mirror, audit events, desired config, and the durable
  **build history**; build-log text is ephemeral (streamed live, not persisted)
  ([0004](../decisions/0004-one-shared-postgres.md),
  [0008](../decisions/0008-durable-build-history-mirror.md)).
- **Integrity and credentials.** A hash-anchored chain (`Trust DB` to manifest to binary)
  rejects tampering ([0005](../decisions/0005-hash-anchored-integrity-with-ed25519.md)). Each
  node's Tor credential is write-only deposited by the `Factory`, read-only for the `Tor Client`,
  and never crosses the network
  ([0006](../decisions/0006-write-only-credential-deposit.md)).
- **Minimal core.** A node offers health, sysinfo with configured inventory sources, pushed
  config, and the port proxy. It runs no operator-supplied payload, so there is no manifest
  signer, no second transport, and no second credential.
- **Topology and deployment.** The `Factory`, `Monitor`, `Tor Client`, and `Datastore` are
  co-located on one trusted host and call directly, with no component fronting another. The
  `Operator Interface` reaches that host over a trusted private network.
