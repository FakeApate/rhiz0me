# 6. Write-only credential deposit

## Status

accepted

## Context

Each `Node`'s Tor client-auth credential lets its holder reach that node. If the credential
leaked, the node's restricted discovery would be defeated. The component that mints
credentials should not be able to read them back, and the credential should never travel over
the network.

## Decision

The `Factory` writes each node's client-auth credential to the `Vault` write-only. The
`Tor Client` reads it read-only to make the connection. The `Monitor` never holds the
credential, and the credential never crosses the network.

Write-only means create-only. The `Factory` creates `<id>.auth_private` once, after the node is
recorded, and never reads, overwrites, or deletes a file in the `Vault`. A revoke creates a
`<id>.revoked` marker beside the credential; the `Tor Client` watcher drops the credential of
every marked node. The `Tor Client` loads credentials only through that watcher, never through
Tor's own `ClientOnionAuthDir` scan, which would also load revoked ones.

## Consequences

A compromised `Factory` cannot read deposited credentials back, and a compromised `Monitor`
holds none. The `Tor Client` is the only reader, and it mounts the `Vault` read-only. The
`Factory` keeps no key copy after the deposit. A revoked credential stays on disk next to its
marker. Create-only is enforced in the `Factory` code (exclusive create), not by file-system
permissions: the `Factory` container mounts the `Vault` read-write.

## Considered alternatives

- The `Monitor` holding credentials, or read-write access for the `Factory`. Rejected: the
  `Monitor` never holds the credential, and write-only deposit limits what a compromised
  `Factory` can read.
