---
sidebar_position: 8
title: Random beacon
---

# Random beacon (RANDOM)

The committee draw needs a seed that no single party can predict or choose. Nira produces one per
epoch with a **commit-reveal** scheme among committee members, in the style of RANDAO. The
contributions are combined with XOR.

## Protocol

```mermaid
sequenceDiagram
  participant M as Committee member (seated in e)
  participant R as RANDOM
  participant C as COMMITTEE
  Note over M,R: epoch e
  M->>R: commit(keccak(secret ‖ id ‖ e+1))
  Note over M,R: epoch e+1
  M->>R: reveal(secret)
  R->>R: mix = mix XOR keccak(secret ‖ id)
  Note over R,C: last block of e+1
  C->>R: finalizeSeed(e+1)
  R->>R: slash committers that did not reveal
  R-->>C: seed = keccak(mix ‖ "SEED" ‖ chainId ‖ e+1)
```

| Step | Who | When | Check |
|---|---|---|---|
| Commit | each seated member, from its duty address | during epoch *e*, for epoch *e+1* | seated; one commit per (epoch, id) |
| Reveal | each member that committed for *e+1*, even if it has since left the committee | during epoch *e+1* | `keccak(secret ‖ id ‖ e+1)` matches the commit; one reveal |
| Finalize | COMMITTEE, inside the epoch transition | last block of *e+1* | — |

The node derives its secret deterministically:
`secret = keccak(dutyPrivateKey ‖ "nira-rand" ‖ chainId ‖ epoch)`. A restarted node can therefore
still reveal what it committed before the restart, and nothing needs to be stored. The secret
cannot be computed without the duty key.

The genesis mix is `keccak("GENESIS" ‖ chainId)`.

## Design properties

| Property | Mechanism |
|---|---|
| Order independence | XOR is commutative, so the proposer's ordering of reveals cannot affect the result |
| Copy resistance | the id is bound into the commitment and into the mixed value; replaying another member's reveal fails the commitment check, and it could not cancel that member's contribution anyway |
| Fixed candidates | the ready list for the draw at the end of *e* closed at the end of *e−1*, before any reveal of *e*, so no validator can join the candidates after learning part of the seed |
| Domain separation | the seed hashes in `"SEED"`, the chain id and the epoch, so it changes every epoch even if no one reveals |
| Liveness | the reveal window is the whole epoch (1,800 blocks), and proposers rotate every block, so a single proposer cannot censor a reveal |

## Last-revealer bias and its price

Commit-reveal has one known weakness. The **last** member to reveal can compute the seed both with
and without its reveal, and then choose whether to reveal: one bit of influence. *k* colluding
members get 2^k choices.

Nira prices that choice:

| Missed reveal | Consequence |
|---|---|
| Slash | 1 % of the bond (1,000 NIRA) |
| Jail | `JAIL_EPOCHS` (24 on mainnet); removed from the committee at the next transition |
| Readiness | none while jailed, so the member also loses future draw chances |

The beacon's output only selects committee seats from a pool in which every validator has equal
power. The value of biasing it is therefore limited to small changes in seat assignment. That
limit holds as long as the honest pool is well above the safety thresholds (see
[Security model](security-model)).

If no member reveals in an epoch, `RandomnessDegraded(epoch)` is emitted and the seed is derived
from the previous mix, still domain-separated by the epoch number.

## Not for application use

The seed becomes public in the last block of each epoch, and committee members can bias it as
described above. Smart contracts must **not** use the beacon, `block.prevrandao` or block hashes
as a source of randomness for games, lotteries or similar uses. Use a dedicated VRF or
commit-reveal scheme instead.
