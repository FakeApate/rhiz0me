# 2. gRPC for service-to-service seams

## Status

accepted

## Context

The `Operator Interface` backend, the `Factory`, and the `Monitor` call each other across
process boundaries on and into the trusted host. These seams benefit from a typed, versioned
contract.

## Decision

The service-to-service seams use `gRPC`, one typed contract per service: `Operator Interface`
to `Factory`, `Operator Interface` to `Monitor`, and `Factory` to `Monitor`.

## Consequences

Each seam has a single typed contract, so caller and callee share a generated interface. The
services depend on a `gRPC` runtime, which is acceptable on the host. A `Node` is not on a
service seam and carries no such runtime (see [3](0003-json-over-tor-for-node-link.md)).

## Considered alternatives

- An untyped or ad-hoc service protocol. Rejected: it gives up the per-service typed contract.
