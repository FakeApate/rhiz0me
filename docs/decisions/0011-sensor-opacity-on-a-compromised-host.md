# 11. Sensor opacity on a compromised host

## Status

accepted

## Decision

A prod `Node` stays unobtrusive on the host it runs on: the build is silent, carries no build
fingerprint, keeps no disk state, opens no clearnet listener, and is installed out of band.
Opacity ends at the operator, who owns the host and places the sensor.
