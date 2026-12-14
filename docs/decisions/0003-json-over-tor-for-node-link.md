# 3. JSON over Tor for the node link

## Status

accepted

## Context

A `Node` is a small, hardened agent on a remote host. The `Monitor` reaches it over Tor to
check reachability and push configuration. The node should stay small, with as little runtime
as possible.

## Decision

The `Monitor`-to-`Node` link uses JSON over Tor. The service-to-service seams on the host use
`gRPC`; the node link does not.

## Consequences

The `Node` needs no extra serialization runtime, which keeps it small. The link gives up the
typed contract that `gRPC` gives the service seams; the `Monitor` and `Node` share the JSON
shape by convention.

## Considered alternatives

- A typed RPC runtime (such as `gRPC`/protobuf) on the node, as used for the service seams.
  Rejected: it adds a serialization runtime to the node, which must stay small.
