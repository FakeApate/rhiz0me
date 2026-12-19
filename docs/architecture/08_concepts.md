# Cross-cutting Concepts

**Status:** authoritative

## Hash-anchored integrity

A `Node` binary runs unattended on a honeypot host that is expected to be compromised, so the
system rejects any binary it did not certify. A running binary cannot verify itself, so the
trust root sits outside the node.
The `Factory`'s `Trust DB` certifies each manifest, the manifest certifies the binary by
SHA-256, and any mismatch is rejected. The `Factory` is the trust root; the node binary carries
no self-signature, because a tampered binary would skip the check. See
[hash-anchored integrity](../decisions/0005-hash-anchored-integrity.md).

The node accepts no runtime payload, so there is no second signing key, no embedded verifier,
and no seed to custody or rotate. The config it accepts is data, not code.

## Least-privilege credential handling

Each `Node` has one client credential, the Tor client-auth private key
(`<id>.auth_private`). The `Factory` writes it to the shared `Vault` write-only and keeps no
copy, the `Tor Client` reads it read-only, and the `Monitor` never mounts it. The credential never
crosses the network. The public line is embedded in the node binary; the private line is the
access credential handed to the operator's Tor client.

Write-only means create-only. The `Factory` creates the file once, after the node is recorded, and
never reads, overwrites, or deletes a file in the `Vault`. A revoke creates a `<id>.revoked` marker
beside the credential, which stays on disk. The `Tor Client` loads credentials only through its
watcher, which drops every marked one; Tor's own `ClientOnionAuthDir` scan would load revoked
credentials too. The `Factory` code enforces create-only with an exclusive create. File permissions
do not, because the `Factory` container mounts the `Vault` read-write.

The Tor client-auth key is the discovery credential: losing it exposes the node to the holder,
so the Monitor stays credential-agnostic. See
[write-only credential deposit](../decisions/0006-write-only-credential-deposit.md).

## Restricted discovery

A `Node` is a Tor v3 onion service with a pre-minted identity, so its `.onion` address is known
before it ships. Tor client authorization restricts discovery to the holder of the matching
credential, so a node stays hidden from anyone else. See
[decentralized access via Tor v3 onion services](../decisions/0001-decentralized-access-via-tor-onion-services.md).

## Vanguards

The node builds its onion circuits with Tor's vanguards in lite mode: the second hop comes from a
small set that changes slowly. An attacker who makes a node open many circuits therefore learns
little about its entry guard, and so about where it runs. The set lives in the runtime directory, so
a restart picks a new one.

## Operator mTLS

Every `Factory` and `Monitor` listener requires TLS 1.3 and a client certificate, and peers are
verified by Ed25519 public key only; certificate fields are ignored. A `Factory`-minted
`operatorctl` embeds its private key and both service public keys. Keys are files: `factory.key`
and `monitor.key` are generated on first start and read only by their owner, public keys sit in
the `factory-pub` and `monitor-pub` volumes, and the `operators` list holds `<name> <base64 key>`
lines read on every handshake. Revoking removes a line, and live connections close within 5
seconds. There is no plaintext mode, and no CA, because pinned keys need no signing key to guard.

Anything without a minted key fails the handshake before a byte of HTTP is parsed, so the exposed
surface of both services is the TLS stack. `/healthz` sits behind the same listener, so a health
probe needs a minted key too. Minting is an offline CLI on the host and no RPC mints or registers an
operator, so a stolen operator binary cannot mint another.

Three layers secure the operator seam:

| Layer | Proves | State |
|---|---|---|
| WireGuard ([ADR 0007](../decisions/0007-remote-operator-over-wireguard.md)) | the machine | deferred |
| mTLS with an embedded key | the client is a Rhiz0me binary minted by this `Factory` | built |
| Person login | the human | later |

See [operator mTLS](../decisions/0009-operator-mtls-with-minted-identity.md).

## Transport split

The service-to-service seams use Connect with typed protobuf contracts. The `Monitor`-to-`Node`
link uses JSON over Tor instead, which keeps the node small with no extra serialization runtime.
Tor is the only transport on the node link. See
[gRPC for service-to-service seams](../decisions/0002-grpc-for-service-seams.md) and
[JSON over Tor for the node link](../decisions/0003-json-over-tor-for-node-link.md).

## Diskless state

The node persists nothing about its operation. `Config` holds `ports` in a `RwLock` in
process memory. Tor state and cache live under a runtime directory that the node
recreates on start. A restart loses the config, so the `Monitor` re-pushes desired config on the
next successful probe. The vault holds the only durable per-node secret, and it lives outside
the node.

## Memory limit

Tor traffic waits in the node's memory when the other side reads slowly. The node caps these
buffers at about 256 MiB. Above the cap arti closes the connections that hold the oldest data
until the total is below 75% of it, so a client that stops reading loses its connection and the
host keeps its memory. The cap does not cover the rest of the process.

## Config push and reconciliation

The `Monitor` is the durable source of intent for a node's config (`ports`).
`PushConfig` writes the desired row, then applies it over Tor. If the node is unreachable, the
write succeeds and the response is `pending`; the prober re-applies the intent on the next
successful probe. A config push is an idempotent full-state replace, and convergence is confirmed
by the next health read-back of the echoed `ports`.

A node that rejects a well-formed config (a bad target, an unknown field, a mapping on the
management port 80) is recorded with `last_error` and skipped until the operator edits the
intent. A transient transport failure sets no error and is retried on the next tick. This gives
a durable, self-healing configuration with no node-side persistence.

## Port proxy

The management port 80 carries the JSON control plane. Every other onion virtual port is a
proxy key. A `host:port` target is a raw byte splice. An `http://host:port` target terminates
HTTP, rewrites the `Host` header to the target, and forwards the request, including WebSocket
upgrades. The target must be `host:port` or `http://host:port`; a scheme-prefixed value is how the
operator selects forwarding rather than splicing. The proxy reads the current config on every
connection, so a config push takes effect without a restart.

An upstream is any service reachable from the honeypot, including a control port an actor
opened on it. Reaching that port over Tor lets the operator characterize it without touching
the host.

## Build history mirror

The `Factory` keeps build jobs and their summaries in memory and retains terminal jobs for its
lifetime. The `Monitor` polls `factory.v1.ListJobs` on the sync interval and upserts each
summary into `builds` (dual backend), keyed by `job_id`, with the Factory's timestamps. Each poll
reconciles the full list, so it needs no cursor; a failed poll leaves the rows intact and retries on
the next tick. `ListBuilds` reads `builds` and never proxies the `Factory`. The mirror is the durable
history:

- It survives a Monitor restart, and the operator can read it while the Factory is down.
- It survives a Factory restart only up to the last successful poll. A job that finished after
  the last poll, or is in flight when the Factory restarts, is absent; the operator re-mints.
- It carries state, timing, and error. Build log text is streamed live by `WatchJob` and is not
  persisted, on either side.
- It is operational evidence, not a trust anchor: a compromised `Monitor` can rewrite it.

## Sensor opacity

A `Node` is a sensor on a honeypot host that is expected to be compromised, so the recorded
actor controls the host and can enumerate its processes, files, and open ports. An actor who
identifies the sensor changes behavior, so the recording loses its value and the sensor becomes
a target. Opacity is a correctness property of the recording, not secrecy for its own sake.

Four properties carry it, each described in its own section: the prod build is silent and
carries no build fingerprint ([static binary and build
hygiene](#static-binary-and-build-hygiene)), the node writes nothing to disk ([diskless
state](#diskless-state)), it opens no clearnet listener ([restricted
discovery](#restricted-discovery)), and its circuits resist entry-guard discovery
([vanguards](#vanguards)). Installation is out of band, so the host carries no service unit or
package record.

Opacity ends at the host's administrator, who is the operator. It is not evasion of a defender:
the operator owns the host, places the sensor, and is the only party it reports to. See
[sensor opacity on a compromised host](../decisions/0011-sensor-opacity-on-a-compromised-host.md).

## Static binary and build hygiene

A `Node` ships as a fully static `musl` binary, built with `cargo-zigbuild`, so it runs on any
Linux host without a glibc version dependency. The release profile is size-oriented: `opt-level
= "s"`, fat LTO, `panic = "abort"`, `strip`, overflow checks on. Prod additionally:

- remaps the repo root, `CARGO_HOME`, and the Rust sysroot to stable placeholders, so panic
  `file!()` strings carry no build-machine paths;
- disables the ELF build-id note (a per-build fingerprint);
- removes the `.comment` section (compiler version strings) with `objcopy`, best effort.

A debug profile (`dbg`) keeps symbols and enables `debug-logging` (tracing to stderr, request
logging, config dumps). Prod is silent by design: no stdout, no stderr, no panics.

## Contract evolution

The service seams are protobuf, and changes are additive: new fields and new RPCs, with enum
zero values treated as defaults. The shared seam major lives in `services/contract`; the Factory
advertises it on every record and the Monitor fails closed on a newer major rather than
misinterpreting a record. Removed RPCs leave their tags reserved.

The node link is JSON without a generator. `contracts/node-protocol/messages.schema.json` is
the written contract; the Rust wire type and the Go projection are hand-maintained, and
conformance tests on both sides assert that a fully populated value serializes exactly the
schema's property set. The Rust config uses `deny_unknown_fields`, so an unexpected field is a
rejection, not a silent ignore. Adding a field means updating the schema, the Rust type, the Go
type, and both tests in the same change.
