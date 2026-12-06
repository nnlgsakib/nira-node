---
sidebar_position: 13
title: Security model
---

# Security model

This page collects the trust assumptions behind the previous pages, what fails when each one is
broken, and the known limits of the design.

## Trust assumptions

| # | Assumption | Protects | If broken |
|---|---|---|---|
| A1 | fewer than 1/3 of **committee** seats are Byzantine | commit safety (no conflicting blocks) | conflicting blocks may be committed; the equivocators are slashed 100 %, and checkpoint finality does not confirm both branches unless A3 also fails |
| A2 | more than 2/3 of committee seats are online and honest | liveness (blocks keep coming) | the chain halts; it does not fork |
| A3 | fewer than 1/3 of the **Active pool** sign conflicting checkpoints | checkpoint finality | both checkpoints may become final, and more than 1/3 of all bonds is provably slashable |
| A4 | more than 2/3 of the Active pool attest | checkpoint progress | checkpoints stop finalizing; blocks continue |
| A5 | the committee seed cannot be predicted when readiness is decided | fair committee sampling | an attacker can concentrate seats in a committee |
| A6 | the network is eventually synchronous | BFT liveness | progress pauses until the network recovers |

## Committee sampling

With equal power and a uniform draw, the number of Byzantine seats in a 100-seat committee drawn
from a large pool with Byzantine fraction *f* is approximately binomial. The probability that it
reaches 34 seats, enough to break commit safety (A1):

| Byzantine share of pool *f* | P(≥ 34 of 100 seats) |
|---|---|
| 10 % | 7 × 10⁻¹¹ |
| 15 % | 2 × 10⁻⁶ |
| 20 % | 7 × 10⁻⁴ |
| 25 % | 3 × 10⁻² |
| 30 % | 2 × 10⁻¹ |

These figures are for a single full draw. In practice the committee changes by at most 33 seats per
epoch, so a bad sample has to build up over several epochs. Commit safety in Nira is therefore
probabilistic, and the margin shrinks quickly once more than about 20 % of the pool is Byzantine.
Checkpoint finality (A3) has no sampling and holds deterministically up to 1/3 of the pool. That is
why integrators handling large values should wait for it.

Other mechanisms keep the sample close to the pool:

- **Readiness before the seed.** An attacker cannot join the candidate list after seeing the seed.
- **Gradual change.** At most 33 % of seats change per epoch, so concentrating seats takes several
  epochs of favourable draws.
- **Rotation.** The 25 longest-seated members leave each epoch, which limits how long any group
  stays seated.
- **Checkpoint finality.** Even a captured committee cannot make a conflicting history final
  without more than 1/3 of the pool.

## Attacks considered

| Attack | Defence |
|---|---|
| Registering someone else's consensus key | proof of possession over `chainId ‖ operator` |
| Nothing-at-stake or long-range rewrites | evidence window < unbonding period; nodes sync from a recent finalized checkpoint |
| Choosing to be ready only when lucky | the ready list closes one epoch before the seed exists |
| Grinding the seed by withholding reveals | 1 % slash and jail per withheld reveal; at most one bit of influence per withheld reveal |
| Copying another member's reveal | the commitment binds the validator id |
| Mass jailing to swing the committee | `MAX_CHANGE` cap; excess removals are deferred |
| A malicious proposer injecting duties | stateless checks in ProcessProposal reject the block |
| Spam through free duties | simulated admission; per-block caps; only registered duty addresses |
| A bug in a system contract installs a bad validator set | bridge checks V1–V4 independently; the transition is rolled back and the old committee stays |
| A system call runs out of gas or panics | cache context plus recovery; the block commits and the failure is counted |
| A privileged key changes the rules | no owner, proxy or admin function exists; rule changes require a chain upgrade |

## Known limits and open items

| Item | Status |
|---|---|
| Last-revealer bias in the beacon | accepted and priced; a threshold-signature beacon (BLS or drand) is a possible upgrade that only replaces the seed input |
| Inactive validators dilute the checkpoint quorum | jailed after 2 silent epochs (inactivity rule), only while finality works |
| Halt when > 1/3 of the committee is permanently gone | members silent 150 blocks are evicted mid-epoch, so losses one at a time never reach 1/3; a sudden loss halts, and after 30 min the nodes recover by themselves ([halt recovery](../validators/halt-recovery)): restart at H+2 from the exported state, authorized by > 2/3 of the Active pool and > 1/3 of the halted committee (whose consensus keys are locked), committee drawn from the whole Active pool |
| Eviction on a small pool | with pool ≈ committee there is rarely a live unseated replacement; members then stay and the epoch-end downtime rule applies |
| Recovery needs a process supervisor | the node exits twice during recovery; without `Restart=always` (or Docker restart policy) it stays down |
| Late return after a recovery | a validator that committed randomness before the halt and reaches the recovered chain after that epoch's reveal window loses 1 % (missed reveal) |
| Same consensus key on two machines (copied keys, restored backup or snapshot) | the [doppelgänger check](../validators/operations#doppelgänger-check) pauses signing 20 s after a start and stops a node that sees its key in use elsewhere; a copy cut off from the network can still double-sign before the signature check sees it |
| Duty key on the node | local key with a double-attestation guard, or `nirad duty signer` on a separate host; an HSM/KMS backend is not built |
| Upgrades without on-chain governance | forks compiled into the binary and scheduled by height; operators install the release before the fork height |
| No external audit yet | contracts, x/sysvalset and the duty path need one before mainnet |

## Operational security for validators

| Asset | Recommendation |
|---|---|
| Operator key | hardware wallet; never on the server |
| Consensus key | on the node, or in a remote signer; never run two nodes with the same key (that is a double sign; the doppelgänger check stops a second copy it can see) |
| Duty key | on the node or in `nirad duty signer`; keep `data/duty_sign_state.json` with it (it is the double-attest guard); never let two signers hold the same key; replace it with `setDuty` if exposed |
| Node | Linux, firewall the RPC ports, use sentry nodes for P2P on large deployments |
