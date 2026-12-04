---
sidebar_position: 4
title: Node logs
---

# Node logs

Consensus logs appear in the node's normal log output (plain text, or JSON with
`--log_format json`) under two modules:

| Module | Content |
|---|---|
| `nira` | chain-wide consensus: per-block summary, epochs, checkpoints, contract events, bridge errors |
| `nira-duty` | this node's own validator duties |

Filter with `--log_level "nira:info,nira-duty:info,*:warn"`, or `nira:debug` for per-validator
detail.

## Per-block summary

```text
INF nira block height=32 epoch=0 signed=7/7 committee=7 duties=7 attested=7 committed=0 revealed=0 ready=0 finalized=30
```

| Field | Meaning |
|---|---|
| `signed` | signers of the previous block / committee votes |
| `committee` | seated validators |
| `duties` | duty txs executed in this block (`duties_failed` is shown when > 0) |
| `attested`, `committed`, `revealed`, `ready` | events in this block |
| `finalized` | newest finalized checkpoint seen by this node |

## Module `nira`

| Level | Message | When |
|---|---|---|
| INF | `nira block` | every block |
| INF | `epoch transition` | every epoch: epoch, committee size, added, removed, gas, wall time |
| INF | `consensus event` | `CommitteeChanged`, `Registered`, `Activated`, `Unjailed`, `EpochSettled`, … |
| INF | `checkpoint opened` / `checkpoint finalized` | every finality interval |
| WRN | `validator slashed` | `Slashed` (kind, amount, tombstone) |
| WRN | `consensus event` | `Jailed`, `RandomnessDegraded`, `CommitteeUnderfilled`, `DoubleAttestSlashed` |
| WRN | `double-sign evidence` | CometBFT reported evidence |
| ERR | `system call failed` | a bridge system call reverted; the chain continues |
| DBG | `consensus event` (Ready / Committed / Revealed / Attested), `missed signatures`, `duty failed` | per validator |

Every event line carries `contract`, `event`, `height`, `source` (`system:<call>`, `duty:<address>`
or a tx hash) and the decoded event fields.

## Module `nira-duty`

| Level | Message | Meaning |
|---|---|---|
| INF | `validator duties enabled` | runner started; shows `duty_address` |
| INF | `duty queued` | a duty was signed and gossiped (`duty`, `height`) |
| WRN | `duty key not bound to a validator; register with nirad duty register-tx` | node is not (yet) a validator |
| WRN | `jail period over but bond was slashed: operator must send unjail() with the top-up` | action needed; shows `top_up_wei` |
| ERR | `validator duties disabled: duty key` | the key file could not be read or created |
| DBG | `duty not due`, `duty check failed` | normal skips |
