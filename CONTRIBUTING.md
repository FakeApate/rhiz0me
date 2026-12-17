# Contributing to Rhiz0me

Rhiz0me is a single maintainer project with a strict gate culture: every component has a headless
check, every generated artifact is committed, and the seam contracts change first. This file
records the workflow so a clean checkout, a fresh agent, and the maintainer all run the same
commands.

## Prerequisites

| Tool | Version | Needed for |
|------|---------|------------|
| Rust (cargo, rustc) | 1.85+ (edition 2024; 1.96 is current) | `node`, `keyfmt`, `credgen` |
| Go | 1.26+ | `services`, `gen`, `operator` |
| `just` | 1.59+ | every recipe |
| `buf` | 1.70+ | proto generation and lint |
| `zig` + `cargo-zigbuild` | 0.16 / 0.22 | static musl node builds |
| `podman` or `docker` | recent | Postgres tests, compose, images |
| `atlas` | 1.2+ | authoring and checking migrations (`scripts/atlas.sh` downloads it when missing) |
| `pre-commit` | recent | local hooks (optional) |

## First run

```sh
just bootstrap      # dev keys, deploy/.env
just check          # the headless gate
just test-pg        # Postgres store contracts in throwaway databases
go -C operator run .   # terminal UI against the local services
```

`scripts/bootstrap.sh` mints `node/keys/` (onion identity and client auth), writes `deploy/.env`
with random Postgres passwords. It never overwrites an existing key.

The unit tests do **not** need bootstrap. `node/tests/fixtures/` carries committed, test-only key
material (onion identity and client-auth public line) selected with `cfg(test)`, so `cargo test`
passes on a clean clone.

## Gates

| Recipe | Scope |
|--------|-------|
| `just check` | format + lint + all unit tests + generated proto/sqlc/atlas checks + the docs gate. No live database. |
| `just check-all` | `check` and `test-pg`. Run before a release. |
| `just test` | unit tests only (Rust node + siblings, Go services + operator, Go under the race detector). |
| `just test-pg` | Postgres-backed store contract tests, one throwaway database per service. |
| `just test-vault-watch` | the tor client's vault watcher against a fake tor; needs inotify-tools and socat. |
| `just lint` | clippy (`-D warnings`), `go vet`, gofmt, `buf lint`. |
| `just fmt` / `just fmt-check` | format or verify every toolchain. |
| `just generated-check` | proto, sqlc, and Atlas drift; fails on a stale committed artifact. |
| `just docker-build` | builds every deployment image. |
| `just stack-up` / `stack-nuke` | compose stack up, and down with volumes and minted operator binaries removed. |
| `just mint-operator <name> [arch]` | mint an operator binary in the running builder and copy it to the repo root (ADR 0009). |

CI (`.github/workflows/ci.yaml`) runs the RFC-safe subset: Rust fmt/clippy/tests, Go vet/tests,
proto and sqlc drift, Atlas drift, the Postgres suites, the vault watcher, and a docs
gate (`scripts/docs-check.sh`: no em-dashes, chapter status lines, ADR index coverage, relative
links). Image builds stay a local gate because they need a container engine.

## Generated code

Committed, never hand-edited:

- `gen/` from `contracts/proto` (`just proto-gen`, buf).
- `services/*/internal/store/**/dbgen/` and `pgdb/` from `sqlc` (`just sqlc-gen`).
- `node/keyfmt` is the shared Rust key format. `credgen` mints the onion identity and client-auth
  credential; the `Factory` calls it.

Hand-maintained and pinned by tests:

- `contracts/node-protocol/messages.schema.json` is the written contract.
- `node/src/wire/` (Rust) and `services/monitor/internal/gen/` plus model types (Go) mirror it.
- `node/src/main_tests.rs` and `services/monitor/internal/model/schema_test.go` assert each wire
  type serializes exactly the schema's properties. Add a field in all four places or the tests
  fail.

## Database and migrations

Two storage planes exist and must stay in step:

- **Postgres** (deployment): `db/trust` for the Factory, `db/config` for the Monitor. Atlas authors
  migrations from `schema.sql`; `rhiz0me-migrate` applies them (`just db-migrate`). Migrations are
  **append-only**: never edit an applied file, add the next one. This keeps an upgraded deployment
  and a fresh one converging on the same schema.
- **SQLite** (standalone fallback): embedded migration dirs under
  `services/factory/registry/internal/store/internal/sqlite/migrations` and
  `services/monitor/internal/store/internal/sqlite/migrations`. They are append-only too, and
  `scripts/atlas-check.sh` fails when a `schema.sql` drifts from its chain.

When a table changes, update, in one change: the Postgres migration, `db/*/schema.sql`, the SQLite
migration, the SQLite `schema.sql`, both `queries.sql` files, regenerate `sqlc`, update the store
implementations, and add the test case so SQLite and Postgres are both exercised: once in the
Monitor's `internal/store/internal/storetest`, or in each backend's test file for the Factory store,
which has no shared contract suite.

SQLite stores are opened with `:memory:` in tests. The Postgres contract tests read `RHIZ0ME_TEST_DB`
and skip when it is unset; `just test-pg` starts one throwaway server and creates **separate**
databases for the Factory and the Monitor because their `nodes` schemas differ. Never point
`RHIZ0ME_TEST_DB` at the live `config` database.

## Contracts and invariants

Read [`AGENTS.md`](AGENTS.md) before changing a seam. The load-bearing invariants:

- Node identity is compile-time (`include_bytes!`), never a runtime lookup.
- Integrity is hash-anchored: the Trust DB certifies the manifest, the manifest certifies the
  binary by SHA-256. The binary carries no self-signature, and no runtime payload is signed.
- Tor client-auth credentials flow Factory -> vault -> Tor client, write-only/read-only; the
  Monitor never holds them.
- A `Node` is diskless: no on-disk config; Tor state lives in an ephemeral runtime directory.
- The Monitor is an untrusted relay: it can delay or drop, it cannot forge.

## Prose and comments

The repo style is terse, declarative, present tense. No em-dashes in prose or comments (use a comma,
semicolon, or period); `scripts/comment-lint.sh` blocks them on added lines. Comments explain the
non-obvious *why*; rationale lives in `docs/architecture/`.
`scripts/comment-lint.sh` also warns on history narration ("no longer", "used to", "anymore").

Docs chapters carry a `**Status:**` line. An ADR holds a title, a status, and the
decision in one or two sentences; its context and design go in the matching chapter. Every ADR is
linked from `docs/architecture/09_architecture_decisions.md`.

## Commits and releases

- Small, scoped commits. Conventional prefixes `feat(scope):`, `fix(scope):`, `refactor(scope):`,
  `docs(scope):`, `test(scope):`, `chore(scope):`.
- Commits are SSH-signed (`git commit -S`). If the signing agent is locked, unlock it first; a
  deliberate unsigned commit is acceptable for an archive checkpoint only.
- A release is a signed tag `vX.Y.Z` after `just check-all`, `just docker-build`, and the compose
  smoke: mint a node, push config, proxy a service over Tor, revoke the node. Record breaking seam
  changes in the tag message.

## Troubleshooting

- **`just test-pg` skips/blocks**: it needs `podman` or `docker`, or a `RHIZ0ME_TEST_PG_URL` base DSN
  plus `psql` on PATH.
