# 9. Operator mTLS with a Factory-minted identity

## Status

accepted

## Context

The `Factory` and `Monitor` seams accept any HTTP client that can reach their ports. The only
control is loopback binding, so any local process can drive the control plane. Only Rhiz0me's own
binaries should be able to open a connection, and anything else should fail before a single HTTP
byte is parsed. This shrinks the exposed surface of both services to the TLS stack.

The node already ships with an identity compiled in at mint (see ADR 0005). The operator can use
the same pattern.

## Decision

Every connection to the `Factory` and the `Monitor` is TLS 1.3 with mutual authentication by
pinned Ed25519 public key. Each side presents a self-signed certificate generated from its key at
startup; the certificate is a carrier and peers read only its public key. There is no CA, no
token, and no plaintext mode.

- The `Factory` and the `Monitor` each generate their own key on first start. A private key is
  read only by its owner, and the two public keys travel in separate volumes, one writer per
  file.
- The `Factory` mints operator binaries offline: `registry operators mint` generates an Ed25519
  key, compiles it into a cold `operatorctl` build together with `factory.pub`, `monitor.pub`, and
  the default addresses, then appends `<name> <public key>` to the `operators` list. The private
  key exists only inside the binary. No RPC mints or registers an operator.
- Both services read `operators` on every handshake. `registry operators revoke <name>` removes
  the line, and each service closes live connections whose key is no longer listed within 5
  seconds.
- The `Monitor` dials the `Factory` with its own key and the pinned `factory.pub`.

The three layers that secure the operator seam:

| Layer | Proves | State |
|---|---|---|
| WireGuard (ADR 0007) | the machine | deferred |
| mTLS with an embedded key (this ADR) | the client is a Rhiz0me binary minted by this `Factory` | built |
| Person login (FIDO2, YubiKey, key) | the human | later |

## Consequences

Curl, browsers, scanners, and unknown local processes fail the handshake. A revoked operator
loses access without a service restart. The `Factory` is the single trust root for operators.

The binary is the credential. A copied binary is a working client until its name is revoked, and
mTLS does not authenticate the person. A stolen operator cannot mint more operators, because
minting is an offline CLI on the host.

`/healthz` sits behind the same listener, so a health probe needs a minted key. An operator built
without a mint (plain `go build`) starts but fails every connection with a message that says it
carries no identity. Each mint is a cold build in a private temp directory, so it is slow.
Revoking an operator ends its open streams with an error.

## Considered alternatives

- X.509 CA run by the `Factory`. Rejected: a CA key to guard and a signing step, for one
  operator.
- Operator-chosen keys (files, keyring, YubiKey PIV). Rejected for now: proves the person, not
  the binary, and PIV needs cgo. Kept as the later login layer.
- FIDO2 challenge login with a session token. Rejected for now: adds a token layer and a library,
  and still needs TLS underneath.
