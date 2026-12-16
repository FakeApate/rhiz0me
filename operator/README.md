# Rhiz0me operator

The operator is one binary: the `operatorctl` CLI when given any argument, and a Bubble Tea v2
terminal UI when given none (`operatorctl monitor watch` on a terminal opens it too). Both talk to the `Factory` over
`factory.v1` and to the `Monitor` over `monitor.v1`, over mTLS with pinned Ed25519 keys. The binary is minted by `registry operators mint`,
which embeds its identity and the service keys; a plain `go build` carries no identity and every command fails.

The TUI is a console for one estate, laid out as workspace tabs: Dashboard (a node list with
per-node state, and per node the Ports, Inventory, Sysinfo, Health and Events sub-tabs), Events,
Builds, and one tab per opened build, which keeps following its log while hidden. Keys: `tab` and
`shift+tab` cycle the tabs, `ctrl+w` closes a build tab once its log is no longer followed, `E` and
`b` jump to the Events and Builds tabs from anywhere (`b` reloads the list), `m` mints a node from
anywhere and opens its build tab. `enter`, `→` and `l` open a node's detail, `esc`, `q`, `←` and `h`
go back (on a build tab `esc` and `q` close it), `[`, `]` and `1`-`5` switch the detail's sub-tabs,
`ctrl+d` and `ctrl+u` page by half a screen, `ctrl+f` and `ctrl+b` by a whole one, `shift+←` and
`shift+→` scroll a pane sideways, `/` filters, `r` on Builds reloads the list, `o` on Events jumps
to an event's node, `enter` on a succeeded build tab opens its node. On the Dashboard `d` downloads
the node, `c` copies its onion address and `R` revokes it. `?` lists every key, `ctrl+c` quits, and
so does a second `esc` or `q` when there is nothing left to go back from. On the Ports sub-tab `a`
adds, `e` edits, `x` removes, `u` undoes one change, `U` undoes all and `p` pushes the staged edits.
Inventory lists the node's hardware and is read when the sub-tab first opens; Sysinfo lists the
values of the last probe or live read. `r` reads either one live. A value the host cannot supply
shows as `not available`.
The mouse works too: click a tab to focus it (middle click closes a build tab), click a sub-tab or
a row to select it, click to close the help or a download result, and scroll the wheel over a pane.
The CLI exposes the same operations for scripts and remote shells.

## Configuration

The operator resolves its runtime configuration at startup, in increasing precedence, from the
built-in defaults, a JSON config file, the environment, and (CLI only) command flags. The config
file is JSON at `os.UserConfigDir()/rhiz0me/operator.json` (Linux `~/.config/rhiz0me/operator.json`). A
missing file leaves the defaults in place; a malformed file is logged and ignored, so a bad edit
never blocks startup. Keys from older GUI builds in the file are ignored. An endpoint change
applies on the next launch, since the live clients are built once at startup.

| Key (file) | Env | Default | Meaning |
|---|---|---|---|
| `factory_addr` | `RHIZ0ME_FACTORY_ADDR` | `https://127.0.0.1:8080` | `Factory` Connect address (minted default) |
| `monitor_addr` | `RHIZ0ME_MONITOR_ADDR` | `https://127.0.0.1:8090` | `Monitor` Connect address (minted default) |
| `rpc_timeout` | `RHIZ0ME_RPC_TIMEOUT` | `0s` (none) | deadline on unary RPCs; live streams are exempt |
| `retry_backoff` | `RHIZ0ME_RETRY_BACKOFF` | `2s` | delay between live-stream reconnect attempts |
| `stream_buffer` | `RHIZ0ME_STREAM_BUFFER` | `64` | server-stream delivery channel capacity |
| `event_cap` | `RHIZ0ME_EVENT_CAP` | `200` | recent events the live model keeps |

Durations are Go duration strings (`2s`, `30s`). The CLI also takes `--addr` and
`--monitor-addr`, which override the resolved endpoints for a single invocation. The unary
`rpc_timeout` deliberately exempts the live telemetry, event, roster, and build watches, so a
long-lived stream is never aborted by it.

## CLI

```sh
operatorctl nodes ls|inspect|mint|rm|download|build|doctor
operatorctl monitor ls|inspect|status|watch
operatorctl monitor config set|show
operatorctl monitor sysinfo <id>
operatorctl monitor inventory <id>
operatorctl monitor events [--follow]
operatorctl monitor builds
```

`nodes` speaks `factory.v1` (mint is asynchronous; use the TUI or `--json` job watch for build
output). `monitor` speaks `monitor.v1`. See the root [README](../README.md) for end-to-end
examples.

## Build

`go build ./...` and `go test ./...` cover the CLI, the TUI, the client, and the console model.
`just build-operator-cli` writes `./operatorctl` at the repo root. The TUI needs no cgo toolchain.
