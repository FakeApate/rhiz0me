# Introduction and Goals

**Status:** authoritative

## Requirements Overview

Rhiz0me is a decentralized honeypot monitoring server. It mints hardened agents, called
`Node`s, that run as Tor v3 onion services on honeypot hosts the operator owns and deliberately
exposes to attack. Each host is expected to be compromised, and the recorded actor controls it,
so the sensor stays unobtrusive on the host it watches.

Functional requirements:

- **Mint and certify node binaries.** The `Factory` builds each `Node` binary with a
  pre-minted identity and certifies it through the `Trust DB`.
- **Restrict discovery.** Each `Node` carries a client-auth credential, so it is reachable
  only by a holder of that credential.
- **Monitor the estate.** The `Monitor` tracks each `Node`'s reachability over Tor.
- **Configure nodes.** The `Monitor` keeps the operator's desired configuration and reconciles
  each reachable node toward it, healing a node that restarted empty.
- **Proxy services.** Each node maps onion virtual ports to upstream services on its host, as a
  raw TCP splice or an HTTP forward with a rewritten `Host` header. An upstream can be a control
  port an actor opened on the honeypot, which the operator reaches over Tor to characterize it.
- **Operate remotely.** The `Operator` drives the system through the `Operator Interface` over a
  private network. The remote transport into that network is a WireGuard tunnel (ADR 0007,
  deferred); today the interface runs inside the trusted network or on the host.

The differentiator is the decentralized approach: nodes are onion services discoverable only
with the right credential, so there is no central, addressable control plane.

## Quality Goals

The qualities that drive the architecture, most important first.
[Chapter 10](10_quality_requirements.md) refines each into measurable scenarios.

| Priority | Quality goal | Motivation |
|----------|--------------|------------|
| 1 | **Confidentiality of the control plane** | The estate has no central addressable endpoint; a `Node` is undiscoverable without its client-auth credential, and the operator seam stays on a private network. |
| 2 | **Integrity and authenticity** | Only a `Factory`-certified binary runs; the Trust DB anchors the manifest and the manifest anchors the binary by digest, and tampering fails closed. |
| 3 | **Operational resilience** | The `Monitor` keeps serving its cached roster and watching known nodes when the `Factory` or Tor is unreachable; the durable build history outlives a `Factory` restart. |
| 4 | **Small, hardened node** | A `Node` runs unattended on a honeypot host that is expected to be compromised, so it stays a small static binary with a stripped, silent prod build, RAM-only state, and no runtime code loading. An actor who identifies the sensor invalidates the recording. |
| 5 | **Operability** | One `Operator` mints, monitors, configures, and proxies services across the estate through a single interface, with live status pushed rather than polled. |

## Stakeholders

Rhiz0me is built and operated by a single maintainer, who is also its sole `Operator`, so it has
no external stakeholders. The operator's expectations are the operability quality goal above
and the `Operator` partner in [context and scope](03_context_and_scope.md).
