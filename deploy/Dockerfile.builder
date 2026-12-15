# syntax=docker/dockerfile:1.7
# Factory plane: the registry API + in-process node builder. Build context = rhiz0me
# repo root (compose sets context: ..).
#   docker build -f deploy/Dockerfile.builder -t rhiz0me-builder .

# credgen + keyfmt are in-repo (rhiz0me/node), so build the minter from the local path
# dependency. No git fetch, no ssh: the minter and the node share one keyfmt (the
# node deps on keyfmt by path), so they cannot drift.
FROM rust:1-bookworm AS credgen
WORKDIR /src
COPY node/keyfmt/ ./node/keyfmt/
COPY node/credgen/ ./node/credgen/
RUN cargo install --path node/credgen --root /out

FROM golang:1.26-bookworm AS factory
WORKDIR /src
# services replaces the shared `gen` module with ../gen, so gen/go.mod must be present
# for `go mod download` (and gen/ source for the build). Copy the go.mod/go.sum first so
# the dependency-download layer stays cached across source-only changes.
COPY gen/go.mod gen/go.sum ./gen/
COPY mtls/go.mod mtls/go.sum* ./mtls/
COPY services/go.mod services/go.sum ./services/
RUN cd services && go mod download
COPY gen/ ./gen/
COPY mtls/ ./mtls/
COPY services/ ./services/
# One Go module builds the registry binary. `registry serve` runs the service and the
# `registry nodes` subcommands drive in-process builds via the shared builder package,
# so offline minting is the `registry nodes build` subcommand, not a separate binary.
RUN cd services && CGO_ENABLED=0 go build -trimpath -o /out/registry ./factory/cmd/registry

FROM rust:1-bookworm
# Shared non-root identity: the builder writes the vault (RW), the tor-client reads
# it (RO). Both run as the SAME uid/gid so the vault's 0700 perms line up across the
# two containers (Dockerfile.tor-client pins the same APP_UID/APP_GID).
ARG APP_UID=10001
ARG APP_GID=10001
RUN groupadd -g "$APP_GID" app && useradd -u "$APP_UID" -g "$APP_GID" -m -s /usr/sbin/nologin app

# The node is compiled at mint time as a fully static musl binary, cross-compilable
# to multiple architectures. cargo-zigbuild uses zig as the C cross-compiler + linker
# for every target, so the C deps (ring, bundled sqlite, zstd) build against musl
# without a per-target gcc. Versions are pinned for reproducibility.
# Pinned to the versions validated for the two Linux musl targets. Revalidate the
# full image build across both targets in CI when bumping these. NOTE: zig's tarball
# naming is `zig-<arch>-<os>-<ver>` (e.g. zig-x86_64-linux-0.16.0); older releases used
# `zig-<os>-<arch>-<ver>`, so the download URL below is coupled to the pinned version.
ARG ZIG_VERSION=0.16.0
ARG CARGO_ZIGBUILD_VERSION=0.25.0
RUN apt-get update \
 && apt-get install -y --no-install-recommends curl xz-utils \
 && rm -rf /var/lib/apt/lists/* \
 && curl -fsSL "https://ziglang.org/download/${ZIG_VERSION}/zig-x86_64-linux-${ZIG_VERSION}.tar.xz" \
      | tar -xJ -C /opt \
 && ln -s "/opt/zig-x86_64-linux-${ZIG_VERSION}/zig" /usr/local/bin/zig \
 && cargo install cargo-zigbuild --version "${CARGO_ZIGBUILD_VERSION}" \
 && cp "$CARGO_HOME/bin/cargo-zigbuild" /usr/local/bin/cargo-zigbuild \
 && rustup target add x86_64-unknown-linux-musl arm-unknown-linux-musleabihf

COPY --from=credgen /out/bin/credgen /usr/local/bin/credgen
COPY --from=factory /out/registry /usr/local/bin/registry
# The node crate is compiled at mint time; it deps on keyfmt by path (node/keyfmt),
# so copying node/ brings it (and credgen) along. Warm the
# node's crates.io deps into the cargo cache so the mint-time build is offline.
COPY node/ /src/node/
# The operator is compiled at mint time with the minted identity overlaid. The module and its
# gen/mtls dependencies are copied and downloaded here so the mint-time build is offline. The
# Go toolchain comes from the golang image; GOCACHE is per mint, so no cache is baked in.
COPY --from=golang:1.26-bookworm /usr/local/go /usr/local/go
ENV PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=local GOPATH=/go
COPY gen/ /src/gen/
COPY mtls/ /src/mtls/
COPY operator/ /src/operator/
RUN cd /src/operator && go mod download && chmod -R a+rX /go
WORKDIR /src
# The node crate's cargo target dir is written at mint time, so the build user must
# own /src (the registry runs as `app` and creates per-node build folders).
RUN (cd /src/node && cargo fetch) || true; chown -R app:app /src
# Pre-create the mountpoints owned by `app`: a fresh named volume inherits the
# ownership of the image path it mounts over, so this is what lets the non-root
# builder write the artifacts/trust db and the vault credential.
RUN mkdir -p /artifacts /trust /vault /factory-key /factory-pub /monitor-pub \
 && chown -R app:app /artifacts /trust /vault /factory-key /factory-pub /monitor-pub
EXPOSE 8080

# The registry drives builds in-process, so it only needs credgen + the node Cargo.toml.
ENV RHIZ0ME_CREDGEN=/usr/local/bin/credgen
ENV RHIZ0ME_CARGO=/src/node/Cargo.toml
ENV RHIZ0ME_OPERATOR_SRC=/src/operator
# The registry defaults to loopback; the container must listen on the seam network.
ENV RHIZ0ME_ADDR=0.0.0.0:8080

USER app
ENTRYPOINT ["/usr/local/bin/registry", "serve"]
