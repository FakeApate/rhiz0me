# 2. gRPC for service-to-service seams

## Status

accepted

## Decision

The seams between the `Operator Interface`, the `Factory`, and the `Monitor` use `gRPC`, with one
typed contract per service.
