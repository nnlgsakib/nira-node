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
| `nirad duty register-tx --operator <addr> [--duty <addr> --duty-pop <hex>]` | print the `STAKING.register` transaction for the operator wallet (`--duty`, `--duty-pop`: key held by a remote signer) |
| `nirad duty pop --operator <addr> --evm-chain-id <id>` | print this duty key's proof for an operator (`register-tx --duty-pop`, or `setDuty`) |
| `nirad duty signer --evm-chain-id <n> --allow <node-ids> [--listen tcp://0.0.0.0:26659]` | run a [remote duty signer](../validators/remote-signer) |
| `nirad duty signer-id` | print the signer's p2p ID (nodes set it as `duty-signer-id`) |
| `nirad recovery prepare <exported.json> --halt-height H [-o out] --home <home>` | turn an export into a [recovery genesis](../validators/halt-recovery); run on the stopped node (reads block H from its block store) |
| `nirad recovery hash <file>` / `sign <file>` / `add-signatures <file> <sig>…` | compare, sign (duty key) and collect recovery signatures |
| `nirad recovery unlock --home <home>` | leave an [automatic recovery](../validators/halt-recovery#unlock-by-hand): restore the consensus signing state, delete the recovery files |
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
| `config/node_key.json` | low | P2P identity; also authenticates the node to a remote duty signer |
| `data/priv_validator_state.json` | — | double-sign protection state; keep with the key |
| `data/duty_sign_state.json` | — | double-attest guard: checkpoint hashes the duty key signed; keep with the duty key |
| `config/genesis.json`, `config.toml`, `app.toml`, `client.toml` | no | configuration |

## Localnet generator

```bash
python scripts/localnet.py --bin ./nirad --out ./localnet --nodes 10 \
  --genesis-validators 7 [--profile devnet|mainnet] [--chain-id …] [--admin 0x…] [--docker] [--image …]
```
