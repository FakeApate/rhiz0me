# 4. One shared Postgres for the Factory and Monitor

## Status

accepted

## Context

The `Factory` and the `Monitor` both need persistent state: the `Factory` uses the `trust`
database and the `Monitor` uses the `config` database.

## Decision

One Postgres server backs both the `Factory` and the `Monitor`. Audit and state records (the
`events` and `builds` tables) live in the `config` database; build-log text is ephemeral,
streamed live and not persisted. Plugin run results are stored in the `plugin_runs` table.

## Consequences

There is one persistence component to run and back up, shared by both services. The two
services are coupled to a single database server.

The server runs two databases isolated by owner role (`trust`, `config`), not schemas in one
database, so a role cannot reach the other database. Their schema and migration history live
under `db/` and are applied by `rhiz0me-migrate`.

## Considered alternatives

- `stub`: the sources state one shared server but record no alternative or rationale.
