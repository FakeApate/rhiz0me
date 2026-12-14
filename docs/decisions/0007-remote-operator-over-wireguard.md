# 7. Remote operator over WireGuard, co-located host

## Status

deferred

## Context

The `Operator` drives the system from a separate machine, while the `Factory`, `Monitor`,
`Tor Client`, `Client-Auth Keystore`, and `Datastore` run on one trusted host. The operator's
traffic must be authenticated and encrypted, and the services should not be fronted by an
extra gateway.

## Decision

When the operator runs off-host, the `Operator Interface` reaches the host through a WireGuard
tunnel, which provides mutual authentication and encryption, so traffic inside it is plain.
Everything else is co-located on the one trusted host. The operator binary talks directly to the
`Factory` and the `Monitor` over Connect; no component fronts another.

## Consequences

If built, there is one trust boundary to secure, the WireGuard tunnel. Inside the host, services
call each other directly without a gateway. The operator machine depends on the tunnel for all
access to the host.

**Current reality.** The tunnel is not built. The `Operator Interface` runs on the trusted host or
inside the same private network and speaks Connect to the `Factory` and `Monitor` over mTLS with pinned Ed25519 keys (ADR 0009).
The compose stack binds `8080` and `8090` to host loopback; the mTLS handshake authenticates and
encrypts every connection. This is the supported deployment; the tunnel extends it to an off-host
operator and adds nothing to the in-host case.
There is no WireGuard stub directory in the tree.

ADR [0009](0009-operator-mtls-with-minted-identity.md) adds application-level mTLS above the tunnel.

## Considered alternatives

- Exposing the services directly, or placing a gateway in front of them. Rejected: a single
  tunnel boundary is simpler, and no component should front another.
- Building the tunnel now. Deferred: the operator is co-located with the trusted host, so the
  private network is sufficient. Build it when an off-host operator exists.
