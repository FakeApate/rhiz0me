# 5. Hash-anchored integrity with Ed25519

## Status

accepted

**Note:** the hash-anchored chain stands. The runtime `Ed25519` payload-signing half is
withdrawn: the node runs no remote payloads, and the code carries no code-signing key, signer, or
verifier. The paragraphs on code signing and key custody below are kept as history.

## Context

A `Node` binary runs unattended on an untrusted remote host. The system must reject any binary
that does not match what the `Factory` certified. A running binary cannot verify itself, so the
trust root sits outside the node.

## Decision

Integrity is hash-anchored. The `Factory`'s `Trust DB` certifies each `Node`'s manifest, the
manifest certifies the binary by SHA-256, and the `Factory` rejects any mismatch when it serves
an artifact. The `Factory` is the trust root; the node binary carries no self-signature.

`Ed25519` code-signing (the `keyfmt` `CODE_SIGN_DOMAIN` scheme) covers payloads the node
receives at runtime, not the node binary. The `Factory` signs a payload with its code-signing
key, and the node verifies it against the `Factory` public key baked in at build time.

**Key custody.** The Factory public key is not configured independently of the signer. The
`Factory` derives it from the signing seed at startup and passes that exact key to every node
build, so the embedded verifier and the manifest signer cannot drift. A raw 32-byte `RHIZ0ME_SIGNING_PUB` remains
an air-gapped override; when present it must equal the derived key. The construction is pinned
across languages by the committed known-answer test in `node/keyfmt`, which the Go signer asserts
verbatim.

## Consequences

A tampered or unrecognized binary is rejected, because the chain from the `Trust DB` to the
binary does not match. The `Factory` is the trust root: its `Trust DB` anchors every node's
integrity. A node accepts a runtime payload only when it carries a valid `Factory` signature.
Rotating the signing key invalidates the embedded verifier in every previously minted node, so
rotation means re-minting nodes.

## Considered alternatives

- Unverified binaries. Rejected: the system could not detect tampering.
- Signing the node binary for self-verification. Rejected: a tampered binary skips the check,
  so a self-signature adds nothing over the hash chain.
- Configuring the code-signing public key independently of the seed. Rejected: the two can
  drift, producing nodes that never accept a plugin manifest the Factory signs.
