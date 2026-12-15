# 9. Operator mTLS with a Factory-minted identity

## Status

accepted

## Decision

Every connection to the `Factory` and the `Monitor` uses TLS 1.3 with mutual authentication by
pinned Ed25519 public key. The `Factory` mints each operator binary with its private key compiled
in. There is no CA, no token, and no plaintext mode.
