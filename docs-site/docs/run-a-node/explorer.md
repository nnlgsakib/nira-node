---
sidebar_position: 4
title: Block explorer (Blockscout)
---

# Block explorer (Blockscout)

Nira runs the stock [Blockscout](https://docs.blockscout.com) in plain-EVM mode. No fork is needed:
the node shows consensus activity as [system transactions](../api/nira-rpc#system-transactions-nirasys-nirasysdebug),
so Blockscout indexes and decodes it like any contract call.

What appears:

| In Blockscout | Comes from |
|---|---|
| user transactions, tokens, contracts, internal transactions | standard JSON-RPC |
| `attest`, `commit`, `reveal`, `unjailByDuty` from validator duty addresses | validator duties |
| `onEpochEnd`, `evict`, `openCheckpoint` from `0xff…fe` | bridge system calls |
| `CommitteeChanged`, `Evicted`, `Slashed`, `Jailed`, `Attested`, `CheckpointFinalized`, rewards… | events of the verified system contracts |

## Explorer node

One node dedicated to the explorer, not exposed to the public:

```toml
# app.toml
pruning = "nothing"                    # Blockscout reads old balances and traces
[json-rpc]
api = "eth,net,web3,txpool,nira,nirasys,debug,nirasysdebug"
```

`debug` lets anyone who can reach the port run expensive traces: keep it on a private network that
only Blockscout reaches. Public RPC nodes keep the default `api`.

## Blockscout settings

```bash
ETHEREUM_JSONRPC_VARIANT=geth
ETHEREUM_JSONRPC_HTTP_URL=http://<explorer-node>:8545
ETHEREUM_JSONRPC_TRACE_URL=http://<explorer-node>:8545
ETHEREUM_JSONRPC_WS_URL=ws://<explorer-node>:8546
CHAIN_TYPE=default
FIRST_BLOCK=1                            # CometBFT has no block 0: without this Blockscout retries it forever
CHAIN_ID=<EVM chain id>
COIN=NIRA
CHAIN_SPEC_PATH=/app/chainspec.json      # genesis contracts and balances, see below
MICROSERVICE_SC_VERIFIER_ENABLED=true    # verification needs the smart-contract-verifier service
```

The system contracts exist from genesis, with no creation transaction. `CHAIN_SPEC_PATH` points to a
geth-style genesis (`{"config":{"chainId":…},"alloc":{"0x…1000":{"code":"0x…","balance":"0x…"},…}}`)
so Blockscout knows them from block 0; `scripts/localnet.py --explorer` writes one.

The smart-contract-verifier must run compilers with `SMART_CONTRACT_VERIFIER__COMPILERS__EXECUTION__TYPE=docker`
on a public explorer (users submit arbitrary contracts); `native` is for local development only.

## Verify the system contracts

Once per network, from `contracts/` (use the build profile of the network, e.g. `FOUNDRY_PROFILE=devnet`):

```bash
for c in 1000:SystemStaking 1001:SystemCommittee 1002:SystemRandom 1003:SystemFinality 1004:SystemReserve; do
  forge verify-contract 0x000000000000000000000000000000000000${c%%:*} src/${c##*:}.sol:${c##*:} \
    --verifier blockscout --verifier-url https://<explorer>/api/ --chain-id <EVM chain id> --watch
done
```

## After a halt recovery

Nothing to change: Blockscout keeps indexing through a [halt recovery](../validators/halt-recovery.md).
The recovered chain starts at block H+2, and the explorer node's JSON-RPC serves H+1 as an empty
[gap block](../api/nira-rpc.md#after-a-halt-recovery), so block numbers and parent hashes stay
contiguous: Blockscout sees no gap and no reorg, and blocks up to H keep their data.

The explorer node also restarts into the recovered chain and moves its old data to `data.halt-H`, so
it no longer serves blocks up to H. Blockscout already has them; to re-index from scratch after a
recovery, start a separate node on the old data for the old range.

Tested on the localnet (2026-12-05): 11 validators, 3 of 7 seated stopped, halt at 127, automatic
recovery about 90 s later. Blockscout showed blocks 1–196 contiguous (127 → gap 128 → 129), no missing
ranges, no non-consensus blocks, no errors in its log, and the block pages served normally.

## Local test

```bash
python scripts/localnet.py --bin ./nirad --out localnet --nodes 4 --docker --explorer
cd localnet && docker compose up -d      # UI http://localhost:3000, API http://localhost:4000
```

Open the UI on port 3000. Port 4000 is the API only (`/api/v2/...`); its root path has no page.
The frontend shares the backend container's network (`network_mode: service:blockscout`) and uses
`NEXT_PUBLIC_API_HOST=127.0.0.1`, so one API address works for the browser and for the frontend's
server side (the backend listens on IPv4 only, while `localhost` can resolve to `::1`).
Without TLS set `NEXT_PUBLIC_APP_PROTOCOL=http`: the frontend defaults to `https` and its API calls then fail
with `ERR_SSL_PROTOCOL_ERROR`. `NEXT_PUBLIC_AD_BANNER_PROVIDER=none` and `NEXT_PUBLIC_AD_TEXT_PROVIDER=none` remove
Blockscout's default ad slots.

Images: pin `ghcr.io/blockscout/blockscout`, `frontend` and `smart-contract-verifier` versions for a
real network. On 2026-12-05 the GHCR `latest` backend tag was v9.0.2 while the newest release was
v12.1.0; the localnet test used v9.0.2 (frontend v2.3.5, verifier v1.11.2).
