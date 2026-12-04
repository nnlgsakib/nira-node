# ADR-0008: Commit-reveal (XOR-mixed) randomness from committee members

- Status: accepted
- Date: 2026-12-04
- Written by: design-spec (protocol-randomness)
- Related: RAND spec, COMM spec, K4

## Context
COMM needs one unpredictable seed per epoch. Block hash alone is grindable by proposers.

## Options considered
| Option | Pros | Cons |
|---|---|---|
| Block hash | trivial | proposer grinding; forbidden by protocol-randomness rules |
| **Commit-reveal among committee, XOR mix, penalties** | simple Solidity, no new crypto, no external trust | each withheld reveal = 1 bit of bias, priced by penalty |
| Threshold BLS beacon | unbiasable | DKG + resharing every epoch rotation; large engineering cost |
| drand via BLS precompile | strong, cheap verify | external liveness/trust dependency |

## Decision
Commit-reveal, commitments bound to validator id and epoch, XOR mix (order-independent), 1% slash + jail for missing reveal, candidate list locked one epoch before the seed's reveals.

## Consequences
- Bias limited to 2^k choices for k colluding withholders, each costing 1,000 coin and a jail. Committee capture by bias remains bounded by FIN (full finality is pool-wide).
- Swappable later: only RAND.FinalizeSeed input changes.

## Revisit when
Monitoring shows non-reveals correlated with an operator, or drand/BLS beacon becomes cheap to integrate on the chosen stack.
