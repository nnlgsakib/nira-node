---
sidebar_position: 2
title: Build and install
---

# Build and install

## From source

```bash
git clone <nira-chain-repo> && cd nira-chain/chain
CGO_ENABLED=1 go build -trimpath -o nirad ./cmd/nirad
sudo install -m 0755 nirad /usr/local/bin/nirad
nirad version
```

The contracts are already in genesis: a node does not need Foundry. To rebuild them (developers
only):

```bash
cd chain/contracts
forge build                          # mainnet/testnet profile  -> out/
FOUNDRY_PROFILE=devnet forge build   # devnet profile           -> out-devnet/
forge test                           # 59 tests incl. invariants
```

## Docker image

```bash
cd chain
docker build -t nirachain/nirad:dev .
docker run --rm nirachain/nirad:dev version
```

The image is based on Debian bookworm-slim and runs as the non-root user `nira` (uid 10001) with
home `/nira/home`. Exposed ports: 26656, 26657, 1317, 8545, 8546, 26660.

## Initialize a home

```bash
nirad init my-node --chain-id nira_9988992-1 --home ~/.nira   # testnet
```

`init` derives the EVM chain id from the chain id (here 9988992) and writes it to `app.toml`. It
creates:

| File | Contents |
|---|---|
| `config/config.toml` | CometBFT config: app mempool, Prometheus on, namespace `nira` |
| `config/app.toml` | app config: JSON-RPC with namespaces `eth,net,web3,txpool,nira`, REST API on, indexer on |
| `config/client.toml` | CLI defaults (chain id) |
| `config/priv_validator_key.json` | ed25519 consensus key |
| `config/node_key.json` | P2P identity |

Then replace `config/genesis.json` with the network's published genesis and check it:

```bash
curl -fsSL <genesis-url> -o ~/.nira/config/genesis.json
nirad genesis validate-genesis --home ~/.nira
sha256sum ~/.nira/config/genesis.json      # compare with the published hash
```
