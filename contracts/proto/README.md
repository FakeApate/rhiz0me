# Service contracts

Two protobuf services, one seam each:

| File | Service | Client | Server |
|------|---------|--------|--------|
| `factory/v1/factory.proto` | `factory.v1.FactoryService` | `Monitor`, `operatorctl` | `Factory` registry |
| `monitor/v1/monitor.proto` | `monitor.v1.MonitorService` | `operatorctl`, TUI | `Monitor` |

The Go bindings under `../../gen/` are committed. Regenerate them after a contract change:

```sh
just proto-gen    # buf generate; requires buf and the local protoc plugins
just proto-check  # regenerate and fail if gen/ differs from the commit
```

`buf.yaml` holds the module and lint configuration; `buf.gen.yaml` pins the two plugins
(`protoc-gen-go`, `protoc-gen-connect-go`) and the `github.com/fakeapate/rhiz0me/gen` package
prefix.

## Evolution rules

- Add fields and RPCs; do not renumber or reuse tags.
- Treat enum zero values as `UNSPECIFIED` defaults.
- Bump the seam major in `services/contract` only for a break that requires the Monitor to
  reject an older record; the Factory advertises it on every `ProvisioningRecord`.
- The node link is separate: JSON over Tor, hand-maintained, pinned to
  `contracts/node-protocol/messages.schema.json` by conformance tests on both sides.
