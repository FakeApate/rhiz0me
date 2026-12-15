# 4. One shared Postgres for the Factory and Monitor

## Status

accepted

## Decision

One Postgres server backs the `Factory` and the `Monitor`, with a separate database and owner role
for each.
