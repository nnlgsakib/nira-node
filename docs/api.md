# Nira Chain — node APIs and monitoring

Every `nirad` node serves the same data three ways. Defaults (`nirad init`) bind to localhost;
public RPC nodes change the listen addresses in `app.toml` / `config.toml`, validators should not.

| Port | Server | What |
|---|---|---|
| 8545 / 8546 | EVM JSON-RPC (HTTP / WS) | `eth_*`, `net_*`, `web3_*`, `txpool_*`, **`nira_*`** |
| 1317 | REST API | **`/nira/v1/*`**, Cosmos REST (bank, auth, comet) |
| 26657 | CometBFT RPC | blocks, `/status`, `/net_info`, `/validators`, `/consensus_state` |
| 26660 | Prometheus | CometBFT metrics + **`nira_*`** consensus metrics |

## Nira explorer API
Read in-process from the system contracts at the latest committed height and cached per block,
so repeated calls within a block cost nothing. Amounts are strings in `anira` (10⁻¹⁸ NIRA).

| REST `GET` | JSON-RPC | Returns |
|---|---|---|
| `/nira/v1/chain` | `nira_chainInfo` | name, network, chain ids, symbol/denom/decimals, height, block time, epoch length, finality interval, committee size/max change, bond, system contract addresses |
| `/nira/v1/consensus` | `nira_consensus` | epoch, epoch start/next heights, blocks recorded this epoch, committee size, active/registered validators, activation/exit queues, ready-for-next-draw, last draw (epoch, seed, added ids), randomness (mix, commits, reveals), last finalized checkpoint + lag, current checkpoint (attestations vs quorum), bridge health (failed system calls, last error) |
| `/nira/v1/committee` | `nira_committee` | seated members with status, keys, consensus address, blocks signed this epoch |
| `/nira/v1/validators?from=1&limit=200&status=active` | `nira_validators(from, limit, status)` | page of validators by id (≤ 200), `next_from` cursor; status ∈ pending, active, jailed, exiting, unbonding, withdrawn, tombstoned |
| `/nira/v1/validators/{id \| 0xOperator \| 0xConsAddr}` | `nira_validator(key)` | one validator + claimable rewards |
| `/nira/v1/checkpoints?limit=50` | `nira_checkpoints(limit)` | newest stored checkpoints (older ones are pruned on chain, the last final one is kept) |
| `/nira/v1/checkpoints/{height}` | `nira_checkpoint(height)` | hash, eligible, attestations, quorum, final, attester budget, window end |
| — | `nira_lastFinalized` | `{height, hash, lag_blocks}` — pool finality for bridges/exchanges |
| `/nira/v1/rewards` | `nira_rewards` | free reserve, reserve balance, unclaimed rewards, attester pot |
| `/nira/v1/supply` | `nira_supply` | total (always 510,000,000 NIRA), reserve, bonded, circulating |

Errors: REST 404 (unknown validator/checkpoint), 400 (bad query), 500; JSON-RPC error `-32000`.

Finality: `eth_getBlockByNumber("finalized")` follows CometBFT (a committed block is final for the
committee). Whole-pool checkpoint finality (ADR-0006) is `nira_lastFinalized`; bridges and exchanges
should wait for it.

Example:
```bash
curl -s localhost:1317/nira/v1/consensus | jq '{epoch, committee_size, last_finalized_height, finality_lag_blocks}'
cast rpc nira_validator 0xOperatorAddress --rpc-url http://localhost:8545
```

## Logs
Consensus logs use module `nira`, in the node's normal log (plain or `--log_format json`).
Filter: `--log_level "nira:debug,*:info"` (more) or `--log_level "nira:info,*:warn"` (quieter).

| Level | Message | When |
|---|---|---|
| INF | `epoch transition` | every epoch: epoch, committee size, added, removed, gas, wall time |
| INF | `consensus event` | `Registered`, `Activated`, `CommitteeChanged` (added/removed/deferred ids), `EpochSettled`, `Unjailed`, `ExitRequested`, `Unbonding`, `Withdrawn`, `KeyRotated`, `Claimed` |
| INF | `nira block` | every block: `height epoch signed=<signers>/<committee votes> committee duties attested committed revealed ready finalized` (+ `duties_failed` when > 0) |
| INF | `checkpoint opened` / `checkpoint finalized` | every finality interval |
| WRN | `validator slashed` | `Slashed` (kind, amount, tombstone) |
| WRN | `consensus event` | `Jailed`, `RandomnessDegraded`, `CommitteeUnderfilled`, `DoubleAttestSlashed` |
| WRN | `double-sign evidence` | evidence received from CometBFT |
| ERR | `system call failed` | a bridge system call reverted (the chain continues; see `bridge` in `/nira/v1/consensus`) |
| DBG | `consensus event` (Ready/Committed/Revealed/Attested), `missed signatures` | per validator |

Every event line carries `contract`, `event`, `height`, `source` (`system:<call>` or the tx hash) and
the decoded event fields.

Validator duties run inside `nirad start` (ADR-0013) and log under module `nira-duty`:
`validator duties enabled` (duty_address), `duty queued` (duty, height), `duty not due` (debug),
`duty key not bound to a validator` (warn, once: register with `nirad duty register-tx`),
`jail period over but bond was slashed: operator must send unjail() with the top-up` (warn, once per epoch).
Duty txs run in BeginBlock; failures log `duty failed` (module `nira`, debug).

## Validator commands
| Command | Does |
|---|---|
| `nirad duty address` | prints the node's duty address (creates `config/duty_key.json`, mode 0600, on first use) |
| `nirad duty register-tx --operator <addr>` | prints `{to, value, data}` for `STAKING.register(consKey, PoP, duty, dutyPoP)`; the operator wallet signs and sends it |
| `nirad duty pop --operator <addr> --evm-chain-id <id>` | the duty key's proof for an operator (remote signer host; `register-tx --duty-pop`, `setDuty`) |

## Prometheus metrics (`:26660/metrics`)
| Metric | Type | Meaning / alert idea |
|---|---|---|
| `nira_epoch` | gauge | contract epoch — alert if not increasing for 2 × epoch length |
| `nira_committee_size` | gauge | CometBFT validators — alert below 4 (min size) |
| `nira_last_commit_signers` | gauge | signers of the previous block — alert below 2/3 of committee + 1 |
| `nira_last_finalized_checkpoint`, `nira_last_opened_checkpoint` | gauge | alert if opened − finalized > 2 intervals |
| `nira_epoch_transition_gas`, `nira_epoch_transition_seconds`, `nira_record_signers_gas` | gauge | vs caps 30 M / 3 M |
| `nira_system_call_failures_total{call}` | counter | any increase is a bug or attack — page |
| `nira_contract_events_total{contract,event}` | counter | activity per event |
| `nira_slashed_nira_total{kind}` | counter | slashed NIRA by kind |
| `nira_duties_total{call,result}` | counter | duty txs run in blocks (attest/commit/reveal/unjailByDuty × ok/failed); sustained `failed` growth = investigate |
| `nira_validator_updates_total{change}` | counter | CometBFT set changes |
| `nira_consensus_*` (CometBFT) | — | height, rounds, missing validators, block interval |
