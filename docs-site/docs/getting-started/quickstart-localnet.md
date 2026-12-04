---
sidebar_position: 1
title: "Quickstart: 10-node localnet"
---

# Quickstart: 10-node localnet

Run a full Nira network on one machine with Docker: 10 nodes, 7 genesis validators, 3 validators
that join at runtime, and Prometheus. It uses the **devnet** contract profile, a 7-seat committee
with 60-block epochs. Rotation, jailing and finality all happen within minutes.

## Prerequisites

| Tool | Version | Used for |
|---|---|---|
| Go | 1.25+ | building `nirad` |
| Foundry (`forge`, `cast`) | 1.x | building contracts, sending transactions |
| Python | 3.11+ | the network generator |
| Docker | Desktop or Engine with Compose v2 | running the nodes |

## 1. Build

```bash
cd chain/contracts
FOUNDRY_PROFILE=devnet forge build      # devnet contracts -> out-devnet/
cd ..
go build -o nirad ./cmd/nirad           # host binary, used to generate node homes
docker build -t nirachain/nirad:dev .   # node image
```

## 2. Generate the network

```bash
python scripts/localnet.py --bin ./nirad --out ../localnet --nodes 10 --genesis-validators 7 --docker
```

For every node, this creates:
- a home directory;
- an **operator key** (`operator.key`, test fixture only);
- a **duty key** (`config/duty_key.json`).

It also writes one genesis with the system contracts predeployed and asserts the fixed
510,000,000 NIRA supply. Nodes 7–9 get a ready-made `register-tx.json`.

## 3. Start

```bash
cd ../localnet
docker compose up -d
docker compose logs -f node0 | grep module=nira
```

Each block prints a consensus summary:

```text
INF nira block height=32 epoch=0 signed=7/7 committee=7 duties=7 attested=7 committed=0 revealed=0 ready=0 finalized=30
```

## 4. Register the three extra validators

The operator wallet sends `register`; the node never holds operator funds.

```bash
for i in 7 8 9; do
  to=$(jq -r .to node$i/register-tx.json); data=$(jq -r .data node$i/register-tx.json)
  cast send $to $data --value 100000ether --legacy \
    --private-key $(cat node$i/operator.key) --rpc-url http://localhost:8545
done
```

These validators become **Active** at the next epoch end. Their nodes then start attesting
checkpoints automatically, which makes them eligible for the committee draw.

## 5. Look around

```bash
curl -s localhost:1317/nira/v1/consensus | jq     # epoch, committee, randomness, finality
curl -s localhost:1317/nira/v1/committee | jq     # seated validators
curl -s "localhost:1317/nira/v1/validators?limit=20" | jq
curl -s localhost:1317/nira/v1/supply | jq        # always 510,000,000 NIRA
open http://localhost:9090                        # Prometheus: try nira_last_finalized_checkpoint
```

## 6. Break something

```bash
docker compose stop node5     # a seated validator goes offline
```

Within one to two epochs:
- the validator misses its randomness reveal and is slashed 1 %;
- it is jailed and removed from the committee, and a replacement is drawn;
- finality continues with the remaining validators.

Restart it with `docker compose start node5`. To bring it back, the operator tops up the slashed
bond once the jail period ends:

```bash
cast send 0x0000000000000000000000000000000000001000 'unjail()' --value 1000ether \
  --private-key $(cat node5/operator.key) --rpc-url http://localhost:8545 --legacy
```

## 7. Stop

```bash
docker compose down        # keep chain data
docker compose down -v     # wipe chain data (then regenerate with step 2)
```

:::note Windows hosts
Node data lives in Docker named volumes, because CometBFT's WAL fails on Windows bind mounts. Docker
Desktop runs all nodes in one VM, so blocks take about 4–5 s here. Production validators run on Linux.
:::
