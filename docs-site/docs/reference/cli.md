---
sidebar_position: 2
title: nirad CLI
---

# `nirad` CLI

| Command | Purpose |
|---|---|
| `nirad init <moniker> --chain-id <id>` | create a home; derives the EVM chain id |
| `nirad start` | run the node (consensus, EVM, APIs and validator duties) |
| `nirad duty address` | print the node's duty address (creates `config/duty_key.json`) |
| `nirad duty register-tx --operator <addr>` | print the `STAKING.register` transaction for the operator wallet |
| `nirad genesis validate-genesis` | check `genesis.json` |
| `nirad comet show-node-id` / `show-validator` | P2P id / consensus public key |
| `nirad status` | node status |
| `nirad export` | export state to JSON |
| `nirad rollback` | roll back one height (recovery) |
| `nirad snapshots …`, `nirad prune …` | state snapshots and pruning |
| `nirad index-eth-tx` | rebuild the EVM transaction index |
| `nirad version` | binary version |

Common flags: `--home <dir>` (default `~/.nira`), `--log_level`, `--log_format json`,
`--log_no_color`.

## Files in a home

| Path | Secret | Notes |
|---|---|---|
| `config/priv_validator_key.json` | **yes** | consensus key: back up, never run two nodes with it |
| `config/duty_key.json` | **yes** | duty key: back up with the consensus key |
| `config/node_key.json` | low | P2P identity |
| `data/priv_validator_state.json` | — | double-sign protection state; keep with the key |
| `config/genesis.json`, `config.toml`, `app.toml`, `client.toml` | no | configuration |

## Localnet generator

```bash
python chain/scripts/localnet.py --bin ./nirad --out ../localnet --nodes 10 \
  --genesis-validators 7 [--profile devnet|mainnet] [--chain-id …] [--admin 0x…] [--docker] [--image …]
```
