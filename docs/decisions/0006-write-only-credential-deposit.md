# 6. Write-only credential deposit

## Status

accepted

## Decision

The `Factory` deposits each node's Tor client-auth credential in the `Vault` write-only, and the
`Tor Client` reads it read-only. The `Monitor` never holds a credential, and a credential never
crosses the network.
