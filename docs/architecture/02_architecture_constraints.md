# Architecture Constraints

**Status:** authoritative

Constraints bind every later decision. Most follow from the threat model: a `Node` runs
unattended on a honeypot host that is expected to be compromised, and the recorded actor
controls that host, so the guarantees are structural, not preferences. Weakening
one breaks a guarantee elsewhere, so the [invariants](#security-and-trust-invariants) do not
move without a new ADR.

## Technical constraints

| Constraint | Source |
|------------|--------|
| A `Node` is reachable only as a Tor v3 onion service. Tor is the only node link; there is no clearnet listener. | [0001](../decisions/0001-decentralized-access-via-tor-onion-services.md) |
| A `Node`'s identity is minted at compile time and baked into the binary, never a runtime lookup, so the `.onion` address is known before the binary ships. | [building block view](05_building_block_view.md) |
| The `Node` stays a small static Rust binary; its link to the `Monitor` is JSON over Tor, so the node carries no gRPC stack or extra serialization runtime. | [0003](../decisions/0003-json-over-tor-for-node-link.md) |
| Service seams are Connect with one typed protobuf contract per seam; `contracts/` changes first, then `gen/` is regenerated. | [0002](../decisions/0002-grpc-for-service-seams.md) |
| The onion key format lives in `node/keyfmt` as the cross-language source of truth, and `credgen` mints both credentials. | [0001](../decisions/0001-decentralized-access-via-tor-onion-services.md) |
| Persistence is one shared Postgres for the `Factory` and `Monitor`; SQLite is the standalone fallback. Migrations are append-only. | [0004](../decisions/0004-one-shared-postgres.md) |
| The `Operator Interface` reaches the trusted host over a trusted private network. |

## Security and trust invariants

These hold across every component and do not weaken:

- The integrity chain `Trust DB` to manifest to binary is hash-anchored, and the node binary
  carries no self-signature, because a binary cannot verify itself. See
  [hash-anchored integrity](08_concepts.md#hash-anchored-integrity).
- A `Node`'s Tor client-auth credential is write-only for the `Factory`, read-only for the
  `Tor Client`, never held by the `Monitor`, and never crosses the network. See
  [least-privilege credential handling](08_concepts.md#least-privilege-credential-handling).
- The `Monitor` holds no signing key and no credential from the node link. It is an untrusted
  relay: it can delay or drop a message, it cannot forge one.
- A `Node` executes only code embedded in its binary at mint. Its runtime inputs are config,
  the host facts its backend reads, and the sockets it proxies to. There is no remote execution path to authorize.
  A node observes and proxies; it does not attack, spread, escalate privilege, or alter its host.
- A prod `Node` is silent, carries no build fingerprint, and keeps no disk state, because the
  recorded actor controls the host. See [sensor opacity](08_concepts.md#sensor-opacity).

## Conventions

- Decisions are recorded as ADRs under [`decisions/`](../decisions/) and indexed in
  [chapter 9](09_architecture_decisions.md).
- Prose is terse, present tense, declarative, and free of em-dashes.
- Generated code is committed: `gen/` (protobuf) and the `sqlc` packages. Change the source,
  regenerate, commit both.
