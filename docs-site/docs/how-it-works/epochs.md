---
sidebar_position: 6
title: Epochs
---

# Epochs

An epoch is `EPOCH_LENGTH` blocks (1,800 on mainnet, about one hour). Epoch *e* covers heights
`[e·L + 1, (e+1)·L]`. All slow-moving state changes happen together at the epoch boundary, in a
single system call, so they are atomic and their order is fixed.

## The epoch transition

On the last block of epoch *e*, during EndBlock, the bridge calls
`COMMITTEE.onEpochEnd(e)` from `SYSTEM_CALLER`, with a gas cap of 30,000,000. Inside that call:

```mermaid
flowchart TD
  A["S1 Settle rewards<br/>RESERVE.settleEpoch"] --> B["S2 Staking epoch work<br/>downtime, activations, exits"]
  B --> C["S3 Finalize seed<br/>RANDOM.finalizeSeed<br/>penalise missing reveals"]
  C --> D["S4 Removal candidates"]
  D --> E["S5 Draw replacements<br/>from readyList[e]"]
  E --> F["S6 Apply changes under caps"]
  F --> G["S7 Record draw, epoch = e+1"]
  G --> H["Return committee keys to bridge"]
  H --> I["Bridge validates V1 to V4<br/>and emits ValidatorUpdates"]
```

| Step | Contract | What happens | Why this position |
|---|---|---|---|
| **S1** | RESERVE | rewards for epoch *e* are credited from each validator's signed-block count | before membership changes, so members removed in S6 are still paid for the epoch they served |
| **S2** | STAKING | 1. downtime check for members seated for the whole epoch 2. Pending validators whose activation epoch has come become Active 3. Exiting validators that are not seated become Unbonding | jailing must happen before S4 so jailed members are removed |
| **S3** | RANDOM | committers that did not reveal are slashed 1 % and jailed; seed = `keccak(mix ‖ "SEED" ‖ chainId ‖ e)` | the seed is fixed only after all reveals of *e* are in |
| **S4** | COMMITTEE | forced removals (pending from earlier epochs, tombstoned, jailed, exiting), then rotation candidates | priority order |
| **S5** | COMMITTEE | random draw from `readyList[e]` | see [Committee selection](committee-selection) |
| **S6** | COMMITTEE | removals and additions within `MAX_CHANGE` and `MIN_SIZE` | bounded change per epoch |
| **S7** | COMMITTEE | `lastDraw` and `currentEpoch` updated | audit trail |

## Atomicity and failure

The whole transition runs in one cache context:

- **Success:** every change commits, and the bridge returns the validator updates to CometBFT.
- **Revert, out of gas, or a committee rejected by the bridge checks:** nothing commits. The
  epoch counter does not advance, and the previous committee stays in office. The error is
  logged, counted in `nira_system_call_failures_total{call="onEpochEnd"}`, and the transition is
  retried at the next epoch boundary (the contract uses its own `currentEpoch`, so the retry
processes the same epoch).

A failed transition therefore delays rotation but never halts the chain or installs a partial
committee.

## Work bounds

Every loop in the transition is bounded by a constant, so the gas cost has a fixed worst case:

| Loop | Bound |
|---|---|
| Reward settlement | committee size + removed members still holding counts |
| Downtime checks | committee size |
| Activations, exits | `MAX_ACTIVATIONS_PER_EPOCH`, `MAX_EXITS_PER_EPOCH` (100 each) |
| Missing-reveal penalties | committers of the epoch (≤ `COMM_SIZE` + `MAX_CHANGE`) |
| Draws | `MAX_DRAW_ATTEMPTS` (200) |

The node reports the gas used (`nira_epoch_transition_gas`) and the wall time
(`nira_epoch_transition_seconds`) of every transition, and logs an `epoch transition` line.

## Per-epoch timeline for a committee member

| When | Member action | Contract effect |
|---|---|---|
| any block of epoch *e* | signs blocks | `signCount` grows |
| first blocks of *e* | reveals the secret it committed during *e−1* (also after leaving the committee) | `mix[e]` updated |
| first blocks of *e*, while seated | commits `keccak(secret ‖ id ‖ e+1)` for the next epoch | `commits[e+1][id]` |
| every checkpoint | attests | finality and attester rewards |
| last block of *e* | — | transition runs; may be rotated out |
| *e+1*, first two blocks | still signs (validator updates apply at h+2) | counted toward *e+1* |
