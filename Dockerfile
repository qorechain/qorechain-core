# Stage 0: the post-quantum library, from its source
FROM rust:1.95-bookworm AS pqc-builder
COPY pqc/ /pqc/
WORKDIR /pqc
RUN cargo build --release --locked

# Stage 1: Build the Go binary
FROM golang:1.26.11-bookworm AS builder

RUN apt-get update && apt-get install -y build-essential && rm -rf /var/lib/apt/lists/*

WORKDIR /build

# Copy go modules first (caching)
COPY go.mod go.sum ./
RUN go mod download

# Copy source
COPY . .

COPY --from=pqc-builder /pqc/target/release/libqorepqc.so /tmp/libqorepqc.so
RUN d="lib/linux_$(go env GOARCH)" && mkdir -p "$d" && cp /tmp/libqorepqc.so "$d/"

# CGO is required by the post-quantum library and by go-ethereum's secp256k1.
ENV CGO_ENABLED=1
RUN go build -trimpath -tags "netgo ledger" -ldflags "-w -s" -o /build/qorechaind ./cmd/qorechaind

# wasmvm (CosmWasm runtime) ships a prebuilt shared library that the binary links
# dynamically; stage it so the runtime image can load it at startup.
RUN cp "$(dirname "$(find /go/pkg/mod -name 'libwasmvm.*.so' | head -1)")"/libwasmvm.*.so /build/

# Stage 2: Minimal runtime
FROM debian:bookworm-slim

RUN apt-get update && apt-get install -y ca-certificates curl jq && rm -rf /var/lib/apt/lists/*

# Copy binary
COPY --from=builder /build/qorechaind /usr/local/bin/

# Copy the wasmvm shared library and refresh the linker cache so the binary can
# resolve libwasmvm.<arch>.so at runtime.
COPY --from=builder /build/libwasmvm.*.so /usr/lib/
COPY --from=pqc-builder /pqc/target/release/libqorepqc.so /usr/lib/
RUN ldconfig

# Copy init scripts
COPY scripts/ /scripts/
RUN chmod +x /scripts/*.sh

# Create non-root user
RUN useradd -r -u 1000 -d /home/qorechaind -s /sbin/nologin qorechaind && \
    mkdir -p /home/qorechaind/.qorechaind && \
    chown -R qorechaind:qorechaind /home/qorechaind

USER qorechaind
WORKDIR /home/qorechaind

# QoreChain RPC, P2P, REST, gRPC, Prometheus, EVM JSON-RPC, EVM WS, SVM JSON-RPC
EXPOSE 26657 26656 1317 9090 26660 8545 8546 8899

ENTRYPOINT ["/scripts/entrypoint.sh"]
