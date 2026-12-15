# 8. Durable build history mirror

## Status

accepted

## Decision

The `Monitor` polls the `Factory`'s job summaries and keeps them as the durable build history.
Build log text is not persisted.
