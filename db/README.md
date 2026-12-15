# Datastore

One Postgres server backs the `Factory` and the `Monitor` (ADR 0004). It holds two databases,
isolated by owner role: `trust` (the `Factory` role) and `config` (the `Monitor` role), created by
`deploy/postgres-init.sh`. Each database's schema and migration history is the canonical source
under `trust/` and `config/` here.

Migrations are applied by `rhiz0me-migrate` (services/cmd/migrate), not by the services at startup.
The compose `migrate-trust` and `migrate-config` jobs run it before the services start, and
`just db-migrate` runs it against the dev database. Atlas authors new migrations (see
`atlas.hcl`); the authoring recipes are `just db-migration-trust`, `db-migration-config`,
`db-migration-factory`, and `db-migration-monitor`. The first two start a throwaway Postgres in
podman or docker. Each migrations folder has an `atlas.sum`; after a manual edit, refresh it with
`scripts/atlas.sh migrate hash --dir file://<folder>`.

## Migrations are append-only

Never edit a migration that may have been applied; add the next number. An upgraded deployment
and a fresh one then converge on the same schema. `scripts/atlas-check.sh` fails when an
`atlas.sum` is stale or a SQLite `schema.sql` does not match its migration chain. It does not
compare the Postgres schemas, which needs a server; `just db-migration-config <name>` reports no
changes when they match.

The SQLite stores carry their own embedded migration chains under:

- `services/factory/registry/internal/store/internal/sqlite/migrations`
- `services/monitor/internal/store/internal/sqlite/migrations`

A schema change touches, in one commit: the Postgres migration, the Postgres `schema.sql`, the
SQLite migration, the SQLite `schema.sql`, both `queries.sql` files, the regenerated `sqlc`
packages, and the shared store contract tests.

## What is where

`trust` (Factory):

| Table | Content |
|-------|---------|
| `nodes` | One certified node: id, manifest digest, monotonic `seq`, lifecycle, revoked_at. |
| `audit` | Append-only Factory actions (mint, revoke), one row each. |

`config` (Monitor):

| Table | Content |
|-------|---------|
| `nodes` | The mirrored roster record (onion, control path, digests, lifecycle, profile, arch, platform). |
| `sync_state` | Singleton: roster cursor, last sync time, last error. |
| `health_samples` | One probe result per row: reachability, RTT, detail. |
| `node_config` | Last observed config per node. |
| `node_desired_config` | Operator intent per node, plus apply state and last rejection. |
| `node_sysinfo` | Last observed host stats per node, as JSON. |
| `events` | Structured audit and operational events. |
| `builds` | Durable build-job summaries mirrored from the Factory. |

## Logs

There is no centralized log store. Build log text is intentionally ephemeral: it streams live to
the `Operator`, and the `builds` table keeps the durable per-job summary (state, timing, error).
The `Monitor`'s structured operational records live in `events`.

## Local Postgres

`just db-up` starts the compose Postgres and waits for health; `just db-psql` opens a shell in
`trust`; `just db-reset` destroys and recreates the container and its data volume.
