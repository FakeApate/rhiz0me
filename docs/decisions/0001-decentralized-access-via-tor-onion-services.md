# 1. Decentralized access via Tor v3 onion services

## Status

accepted

## Context

Rhiz0me monitors and controls an estate of `Node`s on remote, untrusted hosts. The estate must be
reachable without a central, addressable control plane, and a node must not be discoverable by
anyone who happens to find its address.

## Decision

Each `Node` runs as a Tor v3 onion service with a pre-minted identity, so its `.onion` address
is known before it ships. Discovery is restricted with Tor client authorization: the service
is reachable only by a holder of the matching client-auth credential.

## Consequences

The estate needs no central, clearnet control plane, and a node stays hidden from anyone
without its credential. Every node connection depends on the Tor network, and each node
carries a pre-minted identity from the `Factory`.

## Considered alternatives

- A centralized or clearnet control plane. Rejected: the decentralized onion approach is what
  differentiates Rhiz0me, and it keeps nodes undiscoverable without the credential.
