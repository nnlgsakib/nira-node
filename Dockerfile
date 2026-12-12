# Nira Chain node image: `nirad` (node + validator agent). Build from the repo root:
#   docker build -t nirachain/nirad:dev .
# cosmos/evm requires cgo (secp256k1); runtime is glibc (debian bookworm).
FROM golang:1.26-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=1 go build -trimpath -ldflags "-s -w -X github.com/cosmos/cosmos-sdk/version.Name=nira -X github.com/cosmos/cosmos-sdk/version.AppName=nirad -X github.com/cosmos/cosmos-sdk/version.Version=$VERSION" -o /out/nirad ./cmd/nirad

# just the binary (release asset): docker build --target bin -o dist .
FROM scratch AS bin
COPY --from=build /out/nirad /

FROM debian:bookworm-slim
# /nira/home is owned by nira, so a fresh named volume mounted there inherits that owner.
RUN apt-get update && apt-get install -y --no-install-recommends ca-certificates curl \
 && rm -rf /var/lib/apt/lists/* && useradd -m -u 10001 nira \
 && mkdir -p /nira/home && chown nira:nira /nira/home
COPY --from=build /out/nirad /usr/local/bin/nirad
USER nira
# p2p, comet rpc, rest (/nira/v1), evm json-rpc, evm ws, prometheus
EXPOSE 26656 26657 1317 8545 8546 26660
ENTRYPOINT ["nirad"]
