# 8. Durable build history mirror

## Status

accepted

## Context

A mint is a full Rust build that takes minutes. The `Factory` runs it asynchronously: `MintNode`
enqueues a job and returns, `WatchJob` replays state and log then streams live frames. The job
registry and every job summary live in the `Factory` process memory, so a restart loses in-flight
jobs and the whole history. The `Monitor` already owns a durable `builds` table (dual backend)
and a `ListBuilds` RPC, but no production writer: the table is exercised only by tests, and
`operatorctl monitor builds` reads an empty view.

The history must survive a `Factory` restart, be readable while the `Factory` is down, and stay
cheap enough for a small single-host deployment. It is operational evidence, not a trust anchor:
the `Factory` remains authoritative while it runs, and the `Monitor` is already untrusted.

## Decision

The `Monitor` mirrors `Factory` job summaries into `builds` on the roster-sync interval
(`MONITOR_SYNC_INTERVAL`, default 30s).

- `factory.v1` adds `ListJobs` returning every retained job summary, newest first:
  `{job_id, node_id, state, started_at, finished_at, error}`. The `Factory` keeps terminal jobs
  for its process lifetime.
- The `Monitor` calls `ListJobs` once per tick through the registry client and upserts each
  summary, keyed by `job_id`, in a single `builds` row with **the Factory's timestamps**. The poll
  interval is not substituted for `started_at` or `finished_at`.
- The mirror is a full reconcile: the job list is small (one entry per mint since Factory start),
  so each tick upserts every row and needs no cursor. A `queued` row later updates in place to
  `running`, then `succeeded` or `failed`.
- The `Monitor` serves `ListBuilds` from `builds`, never by proxying `ListJobs`.
- The mirror is best-effort and independent of the roster syncer and prober. A failed poll is
  logged, leaves the existing rows intact, and retries on the next tick.
- Build log text stays ephemeral. It streams over `WatchJob` and is not stored on either side;
  the summary is the durable record.

Both stores share the contract tests in `internal/storetest`, so the SQLite and Postgres
backends cannot drift.

## Consequences

The operator keeps a build history across a `Monitor` restart and while the `Factory` is down.
The mirror lags the `Factory` by at most one sync interval, and a `Factory` restart drops the
in-flight job plus any job that finished after the last successful poll; the operator re-mints
those. The `builds` table grows with the `Factory`'s lifetime and has no pruning policy. A
compromised `Monitor` can rewrite or drop its local history, which is acceptable because the
history is operational evidence and the `Factory` remains authoritative while alive. The cost
is one `ListJobs` read per sync tick and one upsert per retained job.

## Considered alternatives

- **Persist jobs in the `trust` DB.** Rejected: it duplicates the Factory's own state in its own
  store and adds a write to every job transition, for a history the Monitor is the natural
  owner of.
- **Stream every job over `WatchJob` from the Monitor.** Rejected: the Monitor needs the job
  list to know what to watch, so `ListJobs` is required anyway; a long stream per job adds
  connections and reconnect logic for data that changes slowly.
- **Push summaries from the Factory over a new stream.** Rejected: a poll is simpler, bounded,
  and idempotent, and the lag is acceptable for a history view. Revisit if the interval proves
  too coarse.
- **Do not mirror.** Rejected: the operator loses history on every Factory restart and cannot
  read it while the Factory is down.
