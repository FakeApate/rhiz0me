#!/usr/bin/env bash
# Build every deployment image from the repo root, mirroring deploy/compose.yaml.
# Uses podman by default, docker if podman is absent; CONTAINER_RUNTIME overrides.
set -euo pipefail

root="$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

runtime="${CONTAINER_RUNTIME:-}"
if [ -z "$runtime" ]; then
  if command -v podman >/dev/null 2>&1; then
    runtime=podman
  elif command -v docker >/dev/null 2>&1; then
    runtime=docker
  else
    echo "docker-build: podman or docker is required" >&2
    exit 1
  fi
fi

for image in builder monitor tor-client migrate postgres; do
  echo "==> $runtime build deploy/Dockerfile.$image"
  "$runtime" build -f "deploy/Dockerfile.$image" -t "rhiz0me-$image:dev" .
done

echo "All deployment images built."
