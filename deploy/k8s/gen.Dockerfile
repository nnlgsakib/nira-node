# Network generator (scripts/localnet.py) in a container: nirad + cast + python. From the repo root:
#   docker build -t nira-gen - < deploy/k8s/gen.Dockerfile
#   docker run --rm -v "$PWD:/src:ro" -v "<out>:/out" nira-gen --out /out/net --nodes 4 --docker \
#     [--profile mainnet --chain-id <id> --admin 0x...]
FROM nirachain/nirad:dev AS nirad
FROM ghcr.io/foundry-rs/foundry:stable
USER root
RUN apt-get update && apt-get install -y --no-install-recommends python3 && rm -rf /var/lib/apt/lists/*
COPY --from=nirad /usr/local/bin/nirad /usr/local/bin/nirad
ENTRYPOINT ["python3", "/src/scripts/localnet.py", "--bin", "nirad"]
