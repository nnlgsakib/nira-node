---
sidebar_position: 4
title: Block explorer (Blockscout)
---

# Block explorer (Blockscout)

Nira runs [Blockscout](https://docs.blockscout.com) in plain-EVM mode. The node shows consensus activity as
[system transactions](../api/nira-rpc#system-transactions-nirasys-nirasysdebug), so Blockscout indexes
and decodes it like any contract call. A small Nira fork (see [Nira pages](#nira-pages)) adds pages
for validators, the committee, randomness, finality and supply; stock Blockscout works without them.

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
INDEXER_DISABLE_EMPTY_BLOCKS_SANITIZER=true  # see "After a halt recovery"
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

## Nira pages

The fork uses the Nira wallet's palette and logo, puts Overview, Validators, My validator and Become a validator in a Consensus menu group, and adds:

| Page | Shows |
|---|---|
| Home (`/`) | the epoch strip: one cell per block of the current epoch, finalized, awaiting finality or still to come, with ticks at checkpoints; committee seats, randomness reveals; blocks, block time, transactions, gas, addresses, active validators |
| Validators (`/validators`) | every validator: id, operator, status (active / jailed / tombstoned), committee seat, blocks signed this epoch, bond |
| Validator (`/validators/<id>`) | operator, duty and consensus addresses, consensus key, bond, accrued rewards, activation |
| Consensus (`/consensus`) | epoch and next epoch block, committee, active validators, last finalized block and lag, randomness commits and reveals, the committee table, recent finality checkpoints, supply and rewards |
| My validator (`/validators/me`) | for the connected operator wallet: lifecycle, node duties, accrued rewards; buttons to claim, change the duty address, unjail with a top-up, leave and withdraw the bond |
| Become a validator (`/validators/register`) | checks the output of `nirad duty register-tx` against the connected wallet and sends it with the 100,000 NIRA bond |

The pages read the node's [REST API](../api/rest-api) through the backend (`/api/v2/nira/*`), so the browser
only reaches Blockscout and the explorer node stays private. The backend passes on only the node's own
read-only endpoints; anything else is 404.

It is based on the last GPL-3.0 releases, backend v10.2.6 and frontend v2.7.2. Later releases use the
Blockscout Licence, which allows modified versions for internal use only. The source is
[nira-explorer](https://github.com/nnlgsakib/nira-explorer) (GPL-3.0); its first commit is the
unmodified upstream code. Build the images:

```bash
scripts/blockscout.sh     # clones nira-explorer into ./nira-explorer and builds
                          # nira-blockscout:dev and nira-blockscout-frontend:dev (all in Docker)
```

Extra settings:

```bash
# backend
NIRA_REST_URL=http://<explorer-node>:1317/nira/v1
# frontend
NEXT_PUBLIC_VALIDATORS_CHAIN_TYPE=nira    # stock frontend images reject this value
NEXT_PUBLIC_COLOR_THEME_DEFAULT=dark
NEXT_PUBLIC_FONT_FAMILY_HEADING='{"name":"Manrope","url":"https://fonts.googleapis.com/css2?family=Manrope:wght@400;500;600;700&display=swap"}'
```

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
recovery, start a separate node on the old data for the old range. Blockscout's empty-blocks
sanitizer re-fetches old blocks from block 1 and crashes every 10 s on the first one the node no
longer serves (`protocol Enumerable not implemented for nil`), so turn it off: it only repairs
blocks wrongly indexed as empty, which does not happen on Nira.

After each recovery, check that Blockscout has every block up to H:

```bash
psql … -c "select from_number, to_number from missing_block_ranges where from_number <= H"
```

Blockscout retries a missing block without a pause (hundreds of requests a second) and the
explorer node can no longer serve blocks up to H. If any are missing (the explorer was down or
behind at the halt), restrict the catch-up to the recovered chain and restart Blockscout:

```bash
BLOCK_RANGES=<H+1>..latest
```

The blocks it already has stay; to fill the missing ones, point a second Blockscout instance, or
this one temporarily, at a node started on the old data (`data.halt-H`). At each start Blockscout
also logs one `ChainSpec.GenesisData` error (it reads block 1 to import the chain-spec accounts):
harmless once they were imported before the recovery; a Blockscout set up after a recovery learns
the genesis contracts when they are first used.

Tested on the localnet (2026-12-05): 11 validators, 3 of 7 seated stopped, halt at 127, automatic
recovery about 90 s later. Blockscout showed blocks 1–196 contiguous (127 → gap 128 → 129), no missing
ranges, no non-consensus blocks, no errors in its log, and the block pages served normally. Three
more recoveries on the same network (halts at 1674, 2507, 2662) kept the explorer contiguous; a
block it lost when it was stopped mid-import (1640) looped until `BLOCK_RANGES=2663..latest`.

## Local test

```bash
scripts/blockscout.sh                    # once: the Nira explorer images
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

`--explorer-images <backend>,<frontend>` selects other images, e.g. stock
`ghcr.io/blockscout/blockscout:<v>,ghcr.io/blockscout/frontend:<v>` (no Nira pages).

Images: pin versions for a real network. On 2026-12-05 the GHCR `latest` backend tag was v9.0.2 while the newest release was
v12.1.0; the localnet test used v9.0.2 (frontend v2.3.5, verifier v1.11.2).
