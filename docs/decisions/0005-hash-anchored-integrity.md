# 5. Hash-anchored integrity

## Status

accepted

## Decision

The `Trust DB` certifies each node's manifest, and the manifest certifies the binary by SHA-256.
The `Factory` is the trust root; the node binary carries no self-signature.
