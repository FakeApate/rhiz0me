# Context and Scope

**Status:** authoritative

## Business Context

Rhiz0me has two external partners: the `Operator` and the `Node`.

```mermaid
flowchart LR
  Operator(["Operator"]) -->|drives, reads status and logs| Rhiz0me["Rhiz0me"]
  Rhiz0me -->|monitors, pushes configuration| Node["Node<br/>(remote, many)"]
```

| Partner | Input to Rhiz0me | Output from Rhiz0me |
|---------|---------------|------------------|
| `Operator` | Build and monitoring commands, configuration | Estate status, build and audit history |
| `Node` | Reachability over Tor | Configuration pushes |

## Technical Context

| Partner | Channel | Protocol |
|---------|---------|----------|
| `Operator` | Private network; mTLS with pinned Ed25519 keys (ADR 0009). | Connect over TLS 1.3 to the `Factory` and `Monitor` |
| `Node` | Tor network | JSON over Tor to the node's client-authed v3 onion service, egressing through the `Tor Client` |
| Service client | Tor network, through the same client-authed onion service | Any TCP or HTTP stream on a mapped virtual port, proxied by the node |

The `Operator` runs the `Operator Interface` on a machine with private-network access to the
trusted host; everything else is co-located on that host. Each `Node` runs on a remote host as a
Tor v3 onion service with a pre-minted identity, discoverable only by the holder of its
client-auth credential. Rhiz0me builds and certifies node binaries but does not deploy them;
getting a binary onto its host is out of band. The internal decomposition is the
[building block view](05_building_block_view.md).
