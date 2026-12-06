# Network generator (scripts/localnet.py) with nirad, cast and the system contracts: makes the
# genesis and the node homes of a new network. Published by the release as nira-gen (the
# node-man dashboard runs it as a Job). From the repo root:
#   docker build -f deploy/k8s/gen.Dockerfile --build-arg NIRAD=ghcr.io/nnlgsakib/nirad:<v> -t nira-gen .
#   docker run --rm -v "<out>:/out" nira-gen --out /out/net --nodes 4 --docker \
#     [--profile mainnet --chain-id <id> --admin 0x...]
ARG NIRAD=ghcr.io/nnlgsakib/nirad:latest
FROM ${NIRAD} AS nirad
FROM ghcr.io/foundry-rs/foundry:stable
USER root
RUN apt-get update && apt-get install -y --no-install-recommends python3 && rm -rf /var/lib/apt/lists/*
COPY --from=nirad /usr/local/bin/nirad /usr/local/bin/nirad
COPY scripts/localnet.py /src/scripts/
COPY contracts/out /src/contracts/out
COPY contracts/out-devnet /src/contracts/out-devnet
ENTRYPOINT ["python3", "/src/scripts/localnet.py", "--bin", "nirad"]
