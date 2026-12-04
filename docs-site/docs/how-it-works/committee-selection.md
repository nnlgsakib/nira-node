---
sidebar_position: 7
title: Committee selection
---

# Committee selection (COMMITTEE)

CometBFT's message complexity grows with the square of the validator count, so the number of block
signers is capped. Nira lets the validator pool grow without that limit. Each epoch, it seats a
random sample of at most `COMM_SIZE` validators and replaces part of the sample at every epoch
boundary.

| Goal | Mechanism |
|---|---|
| bounded consensus cost | at most `COMM_SIZE` (100) signers |
| every honest validator gets seated over time | rotation of the longest-seated members, plus a uniform random draw |
| no validator can choose to be seated | the candidate list is fixed before the seed is known |
| no sudden takeover of the committee | at most `MAX_CHANGE` (33) additions and 33 removals per epoch |
| the committee never vanishes | `MIN_SIZE` (4) floor; members leave only when replaced or forced out |

## Committee state

| Field | Meaning |
|---|---|
| `committee` | ordered list of seated ids: older seats first, then ascending id |
| `seatedEpoch[id]` | epoch in which a member was seated; determines rotation order |
| `lastDraw` | `(epoch, seed, added)`, kept for audit and served by `/consensus` |

## Step S4: who leaves

Removal candidates are taken in this priority order. Each group is sorted by `seatedEpoch`, then
by id:

| Priority | Group | Kind |
|---|---|---|
| R1 | members whose removal was deferred in an earlier epoch | forced |
| R2 | tombstoned members | forced |
| R3 | jailed members | forced |
| R4 | exiting members | forced |
| R5 | the `ROTATION` (25) longest-seated Active members | rotation |

Forced removals happen even without a replacement, as long as the committee stays at or above
`MIN_SIZE` and within `MAX_CHANGE`. Rotation removals happen **only when a drawn replacement is
available**, so rotation never shrinks the committee.

## Step S5: who joins

The candidates are `readyList[e]`: validators that attested a checkpoint during epoch *e−1* while
Active and not seated. The draw is a **partial Fisher–Yates shuffle** over that list, driven by
the epoch seed:

```text
for i = 0, 1, … while drawn < need and i < n and i < MAX_DRAW_ATTEMPTS:
    j    = i + uniform(keccak(seed ‖ "COMMITTEE" ‖ chainId ‖ e ‖ i), n − i)
    swap(cand[i], cand[j])
    if drawable(cand[i]): drawn.append(cand[i])

uniform(x, n): rejection sampling on keccak chains, no modulo bias
```

| Property | How it holds |
|---|---|
| Uniform | each step picks uniformly among the not-yet-picked candidates; rejection sampling removes modulo bias |
| No repetition | Fisher–Yates draws without replacement |
| Re-checked eligibility | `drawable` (Active, not seated, not jailed) is checked at draw time, since a validator may have been jailed after it became ready |
| Bounded gas | at most `MAX_DRAW_ATTEMPTS` (200) iterations; swaps are kept in memory, and the list in storage is never copied |

`need = forced + rotation + empty seats`, capped at `MAX_CHANGE`.

## Step S6: applying the change

```text
budget = MAX_CHANGE
remove forced members in priority order, while budget > 0 and the size stays ≥ MIN_SIZE
   (counting replacements that will fill the seat)
fill = min(drawn, empty seats, MAX_CHANGE)
r    = min(rotation candidates, drawn − fill, remaining budget)
remove the first r rotation candidates
add fill + r drawn validators, seatedEpoch = e + 1
forced members that could not be removed are deferred (R1 next epoch)
```

The result is emitted as `CommitteeChanged(epoch, added, removed, deferred)`. If the committee is
below `COMM_SIZE` afterwards, `CommitteeUnderfilled(epoch, size, wanted)` is emitted as well.

## Behaviour by pool size

| Pool | Behaviour |
|---|---|
| Active pool ≤ `COMM_SIZE` | every ready validator is seated; Nira behaves like a plain BFT chain with equal power |
| Pool slightly larger than `COMM_SIZE` | few candidates per epoch; rotation is limited by the number of replacements available |
| Pool ≫ `COMM_SIZE` | 25 seats rotate every epoch; a member serves about 4 epochs; each ready validator's chance per epoch ≈ 25 / ready-list size |

## Bridge validation

The bridge applies the committee to CometBFT only if it passes checks V1–V4 (size, key format, no
duplicates, change within the cap). See [Node architecture](node-architecture#the-bridge). These
checks duplicate the contract's own rules on purpose: a contract bug cannot install an invalid
validator set.
