---
sidebar_position: 4
title: Consensus
---

# Consensus

Nira orders blocks with **CometBFT**, a Tendermint-family BFT protocol. Nira does not modify the
consensus algorithm. What Nira changes is **who** runs it: the CometBFT validator set is always
the current committee, which the system contracts choose.

## Participants and voting power

| Property | Value |
|---|---|
| Voting set | the seated committee, at most `COMM_SIZE` validators (100 on mainnet) |
| Voting power | exactly **1** per member (no stake weighting, no delegation) |
| Consensus key | ed25519, one per validator, registered in STAKING |
| Proposer selection | CometBFT's weighted round-robin; with equal power it is a uniform rotation |

Since every member has power 1, thresholds are member counts. For a committee of *n*:

| Threshold | Members needed (n = 100) | Used for |
|---|---|---|
| > 2/3 of power | 67 | prevote and precommit quorums: committing a block |
| > 1/3 of power | 34 | proof of a round lock; liveness bound |

## One height

Each height runs one or more **rounds**. A round has three voting steps:

```mermaid
sequenceDiagram
  participant P as Proposer (round r)
  participant M as Committee members
  P->>M: Proposal(block)
  Note over M: ProcessProposal: validate the block
  M->>M: Prevote(block hash or nil)
  Note over M: wait for over 2/3 prevotes
  M->>M: Precommit(block hash or nil)
  Note over M: over 2/3 precommits for the same hash: COMMIT
  M->>M: FinalizeBlock, Commit, then wait timeout_commit
```

If the proposer is offline or its block is invalid, members prevote and precommit `nil`, and the
next round starts with the next proposer. Timeouts grow with each round
(`timeout_propose` 3 s + 0.5 s per round, `timeout_prevote` and `timeout_precommit` 1 s + 0.5 s
per round).

Block time is set by `timeout_commit`, the pause after a commit before the next height: 2 s on
mainnet and 1 s on devnet.

## Guarantees

| Property | Holds while | Meaning |
|---|---|---|
| **Safety** | fewer than 1/3 of committee members are Byzantine | at most one block is committed per height; there are no forks or reorgs |
| **Liveness** | more than 2/3 of committee members are online and honest, and the network is eventually synchronous | new blocks keep being committed |
| **Accountability** | always | two conflicting votes by the same key form **double-sign evidence**, which any honest node includes in a block |

When more than 1/3 of the committee is offline the chain **halts**. It does not fork. Blocks
resume as soon as enough members are back online.

The committee is a sample of the pool, so the safety bound above concerns the *committee*. The
stronger, pool-wide guarantee comes from [checkpoint finality](checkpoint-finality).

## Facts recorded from consensus

Every block carries information about the block before it. The bridge records it in STAKING:

| Input | Source | Recorded as |
|---|---|---|
| Signers of block *h−1* | `LastCommit` of block *h* | `signCount` per validator for the current epoch; drives rewards and the downtime rule |
| Double-sign evidence | CometBFT evidence pool | `Slash(…, DoubleSign, tombstone)`; at most 16 per block, and no older than `EVIDENCE_MAX_AGE` |

CometBFT verifies evidence before including it. The contracts trust the bridge's list and map
each consensus address to a validator id with `STAKING.idOfConsAddr`. Keys that were rotated away
stay mapped, so evidence signed with an old key still slashes.

## Validator set changes

At the last block of an epoch, `COMMITTEE.onEpochEnd` returns the new committee and the bridge
emits CometBFT `ValidatorUpdate`s. CometBFT applies an update returned at height *h* starting
from height **h + 2**. The epoch boundary is therefore always two blocks of overlap in which the
outgoing members still sign. Nira accounts for this:

- the outgoing members' signatures for those blocks are still counted and rewarded;
- the downtime rule ignores members who were not seated for the whole epoch.

Each change is capped at `MAX_CHANGE` additions and `MAX_CHANGE` removals (33 of 100 on mainnet),
which keeps more than 2/3 of the previous committee in the next one. A sudden change of more than
1/3 of voting power, which would weaken CometBFT's light-client and safety assumptions, is
impossible by construction.
