---
sidebar_position: 2
title: JSON-RPC (nira_*)
---

# JSON-RPC: the `nira_*` namespace

The same data as the [REST API](rest-api), on the EVM JSON-RPC port (8545 HTTP, 8546 WS). It is
enabled by `api = "eth,net,web3,txpool,nira"` in `app.toml`. Errors use code `-32000`.

| Method | Params | Returns |
|---|---|---|
| `nira_chainInfo` | — | like `GET /chain` |
| `nira_consensus` | — | like `GET /consensus` |
| `nira_committee` | — | like `GET /committee` |
| `nira_validators` | `from, limit, status \| null` | like `GET /validators` |
| `nira_validator` | `key` (id, operator or consensus address, as a string) | like `GET /validators/{key}` |
| `nira_checkpoints` | `limit` | like `GET /checkpoints` |
| `nira_checkpoint` | `height` | like `GET /checkpoints/{height}` |
| `nira_lastFinalized` | — | `{height, hash, lag_blocks}` |
| `nira_rewards` | — | like `GET /rewards` |
| `nira_supply` | — | like `GET /supply` |

## Examples

```bash
rpc() { curl -s -X POST localhost:8545 -H 'content-type: application/json' \
  -d "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"$1\",\"params\":${2:-[]}}"; }

rpc nira_lastFinalized
# {"jsonrpc":"2.0","id":1,"result":{"hash":"0xfb1b…","height":90,"lag_blocks":16}}

rpc nira_validators '[1, 20, "active"]'
rpc nira_validator '["0xOperatorAddress"]'
rpc nira_checkpoint '[90]'
```

With Foundry:

```bash
cast rpc nira_consensus --rpc-url http://localhost:8545
```

## For bridges and exchanges

`eth_getBlockByNumber("finalized")` follows CometBFT: a committed block is final for the
committee. For the stronger whole-pool guarantee, call `nira_lastFinalized` and treat heights
≤ `height` as finalized by more than 2/3 of all validators.
