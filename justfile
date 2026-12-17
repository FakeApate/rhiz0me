# Rhiz0me monorepo task runner. Run `just` to list recipes.
set shell := ["bash", "-euo", "pipefail", "-c"]

root := justfile_directory()
# podman by default; `CONTAINER_RUNTIME=docker just ...` on engines without podman.
runtime := env("CONTAINER_RUNTIME", "podman")
compose := runtime + " compose --env-file deploy/.env -f deploy/compose.yaml"

default:
    @just --list

# ---------------------------------------------------------------------------
# Bootstrap
# ---------------------------------------------------------------------------

# Mint dev keys + deploy/.env.
bootstrap:
    ./scripts/bootstrap.sh

# Mint only the gitignored dev key material and deploy/.env.
keys:
    @test -f node/keys/hs_identity.key || ./scripts/bootstrap.sh --keys-only

# ---------------------------------------------------------------------------
# Build
# ---------------------------------------------------------------------------

# Build every component.
build: build-node build-services

build-node: keys
    cd node && cargo build
    cd node/credgen && cargo build

build-services:
    cd gen && go build ./...
    cd mtls && go build ./...
    cd services && go build ./...
    cd operator && go build ./...

# Build the operator CLI and TUI.
build-operator-cli:
    go -C operator build -o ../operatorctl .

# ---------------------------------------------------------------------------
# Test
# ---------------------------------------------------------------------------

test: test-node test-mtls test-services test-operator

test-node:
    cd node && cargo test
    cd node/keyfmt && cargo test --features mint
    cd node/credgen && cargo test

test-mtls:
    cd mtls && go test -race ./...

test-services:
    cd services && go test -race ./...

test-operator:
    cd operator && go test -race ./...

# The tor client's vault watcher against a fake tor; needs inotify-tools and socat.
test-vault-watch:
    ./scripts/vault-watch-test.sh

# Postgres-backed store contract tests in throwaway databases.
test-pg:
    ./scripts/test-pg.sh

# ---------------------------------------------------------------------------
# Checks
# ---------------------------------------------------------------------------

# Everything that does not need a live Postgres.
check: fmt-check lint test generated-check docs-check

# check + Postgres suites.
check-all: check test-pg

lint: lint-node lint-go lint-proto

lint-node: keys
    cd node && cargo clippy --all-targets -- -D warnings
    cd node/keyfmt && cargo clippy --all-features --all-targets -- -D warnings
    cd node/credgen && cargo clippy --all-targets -- -D warnings

lint-go:
    cd mtls && go vet ./...
    cd services && go vet ./...
    cd operator && go vet ./...
    ./scripts/gofmt-check.sh mtls services operator

lint-proto:
    cd contracts/proto && buf lint

fmt:
    cd node && cargo fmt
    cd node/keyfmt && cargo fmt
    cd node/credgen && cargo fmt
    cd mtls && go fmt ./...
    cd services && go fmt ./...
    cd operator && go fmt ./...

fmt-check:
    cd node && cargo fmt --check
    cd node/keyfmt && cargo fmt --check
    cd node/credgen && cargo fmt --check
    ./scripts/gofmt-check.sh mtls services operator

# ---------------------------------------------------------------------------
# Generated code
# ---------------------------------------------------------------------------

generated-check: proto-check sqlc-check atlas-check

proto-gen:
    cd contracts/proto && buf generate

proto-check: proto-gen
    git diff --exit-code -- gen

sqlc-gen:
    cd services/factory/registry && go tool sqlc generate
    cd services/monitor/internal/store && go tool sqlc generate

sqlc-check: sqlc-gen
    git diff --exit-code -- \
      services/factory/registry/internal/store/internal/sqlite/dbgen \
      services/factory/registry/internal/store/internal/pg/pgdb \
      services/monitor/internal/store/internal/sqlite/dbgen \
      services/monitor/internal/store/internal/pg/pgdb

atlas-check:
    ./scripts/atlas-check.sh

# Prose rules, chapter status lines, ADR index coverage, relative links.
docs-check:
    ./scripts/docs-check.sh

# ---------------------------------------------------------------------------
# Migrations (author with atlas; apply with rhiz0me-migrate)
# ---------------------------------------------------------------------------

db-migration-trust name:
    ./scripts/atlas-pg.sh migrate diff {{name}} --env trust

db-migration-config name:
    ./scripts/atlas-pg.sh migrate diff {{name}} --env config

db-migration-monitor name:
    cd services/monitor/internal/store && {{root}}/scripts/atlas.sh migrate diff {{name}} --env local

db-migration-factory name:
    cd services/factory/registry && {{root}}/scripts/atlas.sh migrate diff {{name}} --env local

# ---------------------------------------------------------------------------
# Local mint (needs cargo-zigbuild + zig; bypasses the compose stack)
# ---------------------------------------------------------------------------

mint profile="prod" arch="x86_64": keys
    cargo build --quiet --manifest-path node/credgen/Cargo.toml
    RHIZ0ME_CREDGEN={{root}}/node/credgen/target/debug/credgen RHIZ0ME_CARGO={{root}}/node/Cargo.toml RHIZ0ME_DATA={{root}}/data/nodes go -C services run ./factory/cmd/registry nodes build --profile {{profile}} --arch {{arch}}

# ---------------------------------------------------------------------------
# Deployment images
# ---------------------------------------------------------------------------

docker-build:
    ./scripts/docker-build.sh

# ---------------------------------------------------------------------------
# Postgres dev database
# ---------------------------------------------------------------------------

db-up:
    {{compose}} up -d --build --wait postgres

db-down:
    {{compose}} stop postgres

db-psql:
    {{compose}} exec postgres psql -U postgres -d trust

db-logs:
    {{compose}} logs -f postgres

# DESTROY the dev database (container + db-data volume), then recreate it.
db-reset:
    -{{compose}} rm -sf postgres
    -{{runtime}} volume rm -f db-data
    {{compose}} up -d --build --wait postgres

# Apply db/ migrations to the running dev Postgres.
db-migrate:
    {{compose}} run --rm --build migrate-trust
    {{compose}} run --rm --build migrate-config

# ---------------------------------------------------------------------------
# Full compose stack
# ---------------------------------------------------------------------------

stack-up:
    {{compose}} up -d --build --wait

# Mint an operator binary inside the running builder and copy it here (ADR 0009).
mint-operator name arch="amd64":
    {{runtime}} exec builder registry operators mint --name {{name}} --arch {{arch}} --out /artifacts/operators
    {{runtime}} cp builder:/artifacts/operators/operatorctl-{{name}}-linux-{{arch}} ./operatorctl-{{name}}-linux-{{arch}}
    {{runtime}} cp builder:/artifacts/operators/operatorctl-{{name}}-linux-{{arch}}.sha256 ./operatorctl-{{name}}-linux-{{arch}}.sha256
    chmod 0700 ./operatorctl-{{name}}-linux-{{arch}}
    {{runtime}} exec builder rm -f /artifacts/operators/operatorctl-{{name}}-linux-{{arch}} /artifacts/operators/operatorctl-{{name}}-linux-{{arch}}.sha256

stack-down:
    {{compose}} down

# Stop the stack AND remove all volumes (DESTROYS data, keys, artifacts).
# Minted operators carry keys of the removed stack, so they go with it.
stack-nuke:
    {{compose}} down -v
    rm -f {{root}}/operatorctl-*-linux-*

stack-ps:
    {{compose}} ps

# ---------------------------------------------------------------------------
# Cleaning
# ---------------------------------------------------------------------------

clean:
    -cd node && cargo clean
    -cd node/keyfmt && cargo clean
    -cd node/credgen && cargo clean

# Remove local dev secrets too (a cold-start checkout).
distclean: clean
    -rm -rf node/keys deploy/.env
