---
sidebar_position: 2
title: JSON-RPC (nira_*)
---

# JSON-RPC: the `nira_*` namespace

The same data as the [REST API](rest-api), on the EVM JSON-RPC port (8545 HTTP, 8546 WS). It is
enabled by `api = "eth,net,web3,txpool,nira,nirasys"` in `app.toml` (the default). Errors use code `-32000`.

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

## System transactions (`nirasys`, `nirasysdebug`)

Validator duties (attestations, randomness commits and reveals, unjail) and the bridge's system calls
(epoch transition, evictions, checkpoint opening) run inside the block, not as signed EVM
transactions. With `nirasys` enabled (the default) the standard `eth_*` methods show each one that
did something visible as a **system transaction**, after the block's EVM transactions, so wallets,
indexers and explorers see the consensus events (`CommitteeChanged`, `Evicted`, `Slashed`,
`Jailed`, `Attested`, `CheckpointFinalized`, …) like any other contract event.

| Field | Value |
|---|---|
| `hash` | `0x4e495241535953 01` ‖ height (8 bytes) ‖ index (4 bytes) ‖ 12 zero bytes — starts with `NIRASYS` in ASCII |
| `from` | `0xff…fe` (bridge system call) or the validator's duty address (duty) |
| `to` | the system contract called |
| `input` | the call data (decodable with the system contract ABIs) |
| `gasPrice`, `value`, `nonce`, `v`, `r`, `s` | 0 — authorized by consensus, not signed |
| receipt | `status` 1, the call's logs; `logIndex` continues after the EVM transactions' logs |

Covered methods: `eth_getBlockByNumber`/`ByHash`, `eth_getBlockReceipts`, `eth_getTransactionByHash`,
`eth_getTransactionReceipt`, `eth_getTransactionByBlock*AndIndex`, `eth_getBlockTransactionCountBy*`,
`eth_getLogs`. Not covered: `eth_subscribe("logs")`; poll `eth_getLogs` instead. The `recordSigners`
call made every block is not shown (it emits no events).

`nirasysdebug` (with `debug`) adds the system transactions to `debug_traceTransaction` and
`debug_traceBlockByNumber`/`ByHash` with `callTracer`: one call frame each, no inner calls. The block
traces use geth's format (`[{txHash, result}]`). Enable `debug` and `nirasysdebug` only on a private
node, such as an explorer's: tracing is expensive.

The records are FinalizeBlock events kept by CometBFT with the block results; they are not part of
the app hash, so a node with a different `api` setting stays in consensus.

### After a halt recovery

A [recovered chain](../validators/halt-recovery.md) starts at block H+2, where H is the last block of
the halted chain; H+1 is never committed. With `nirasys` enabled, JSON-RPC keeps block numbers and the
hash chain contiguous anyway:

| Block | `parentHash` | Notes |
|---|---|---|
| H | as before | last block of the halted chain |
| H+1 | hash of H | **gap block**: no transactions, `gasUsed` 0, `miner` the zero address, other header fields copied from H+2; `hash` = `keccak256("nira-gap-block" ‖ H+1 as 8 bytes ‖ hash of H)` |
| H+2 | hash of the gap block | first block of the recovered chain; its CometBFT parent is empty |

The gap block exists only in JSON-RPC. `eth_getBalance` at H+1 returns the balance after H (the
recovered chain's genesis balances, read from `genesis.json`); other state calls at H+1 (`eth_call`,
`eth_getCode`, …) fail, because no committed state exists for that height. Blocks at and below H are not served by a node that went through
the recovery: its old data was moved to `data.halt-H`. Index them before the halt, or serve them from a
node started on that data.
