---
sidebar_position: 12
title: Slashing and jailing
---

# Slashing and jailing

Penalties fall into two classes:

- **Safety faults** prove that a validator signed contradictory statements. They are punished with
  the full bond and a permanent ban.
- **Liveness faults** show that a validator did not do its job. They remove the validator from
  duty for a while, at a small cost or none.

## Fault table

| Fault | Detected by | Proof | Slash | Status after |
|---|---|---|---|---|
| **Double sign**: two blocks or votes for the same height and round | CometBFT evidence | signed by the consensus key | 100 % | Tombstoned |
| **Double attest**: two checkpoint hashes for the same height | anyone, through `reportDoubleAttest` | signed by the duty key | 100 % | Tombstoned |
| **Missed reveal**: committed but did not reveal | RANDOM, at the epoch end | contract state | 1 % | Jailed |
| **Silent seat**: a committee member missed 150 blocks in a row (≈ 5 min) | STAKING, every block (`recordSigners`) | CometBFT commit (absent votes) | 0 % | stays Active, **unseated mid-epoch** (replaced by a drawn live validator), not drawn back before the next epoch; paid for the blocks it signed |
| **Downtime**: signed < 50 % of an epoch's recorded blocks while seated for the whole epoch | STAKING, at the epoch end | `signCount` | 0 % | Jailed |
| **Inactivity**: Active, no accepted attestation for 2 full epochs, while a checkpoint finalized in that window | STAKING, at the epoch end (256 ids per epoch), or anyone through `reportInactive(id)` | `lastAttestEpoch` | 0 % | Jailed |

The inactivity rule keeps silent pool members from diluting the checkpoint quorum. It applies
only if some checkpoint finalized inside the window: if attestations fail for everyone (a bug, a
network-wide outage), nobody is jailed.

Eviction is not a punishment: it only keeps the committee full of signing members, so a chain
that loses members one at a time never drifts toward the 1/3 halt line. At most 33 seats per epoch
change in total (evictions and the epoch-end transition share the limit), and a member is replaced
only if a live, unseated validator from the last draw's ready list is available; otherwise it stays
and the downtime rule applies at the epoch end.

Slashed funds go to RESERVE. They are not burned, so the supply invariant holds.

## Slash mechanics

`STAKING.slash(id, fraction, kind, tombstone)` is callable only by system contracts:

1. `amount = bond × fraction`, **rounded up** and capped at the bond.
2. `bond −= amount`, and `amount` is transferred to RESERVE.
3. If `tombstone`: status becomes Tombstoned, the validator leaves the pool, and any remaining
   bond enters the exit queue. Otherwise an Active or Pending validator is jailed.
4. `Slashed(id, kind, amount, tombstone)` is emitted.

The operation is idempotent: slashing a Withdrawn or Tombstoned validator does nothing. Evidence
for one validator submitted twice therefore cannot slash it twice.

## Jail

```text
status           = Jailed
jailedUntilEpoch = currentEpoch + JAIL_EPOCHS        (24 on mainnet, ≈ 1 day)
```

While jailed, a validator:

- is removed from the committee at the next transition (forced removal);
- leaves the finality pool (`activeCount` drops), so it is not counted in `eligible`;
- cannot be drawn and earns nothing.

## Leaving jail

| Case | Who acts | Call |
|---|---|---|
| Bond still full (downtime, inactivity) | the node, automatically | `unjailByDuty()` as a duty |
| Bond reduced (missed reveal) | the operator | `unjail()` with `msg.value = 100,000 − bond` |

Both require `currentEpoch ≥ jailedUntilEpoch`. Afterwards the validator is Active again, with
`activeSince` reset to the current height. It becomes drawable once it attests again.

The bond must be exactly 100,000 NIRA again for a validator to return. Every validator in the pool
therefore always has the same stake at risk.

## Evidence windows

| Window | Mainnet | Requirement |
|---|---|---|
| `EVIDENCE_MAX_AGE` | 604,800 blocks (≈ 14 days) | evidence older than this is rejected |
| `UNBONDING_BLOCKS` | 907,200 blocks (≈ 21 days) | must be longer than the evidence window |

A validator that misbehaves and then exits is still slashable until it can withdraw.
