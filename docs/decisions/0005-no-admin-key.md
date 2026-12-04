# ADR-0005: No admin key; staking changes only via chain upgrade

- Status: accepted
- Date: 2026-12-04
- Written by: design-protocol
- Related: R-C4, K6, T5

## Context
Whoever can change the staking contract controls the validator set and therefore the chain.

## Options considered
| Option | Pros | Cons |
|---|---|---|
| Chain upgrade only | No privileged key to steal; changes need validators to run new software | Slow bug response (coordinated upgrade) |
| Governance contract + timelock | On-chain process | More scope and attack surface now |
| Multisig admin | Fast | Multisig controls the chain |

## Decision
No admin key. System contracts are non-upgradeable from inside the EVM; new code/params are written into state by the node software at an agreed upgrade height.

## Consequences
- Emergency fixes need a coordinated validator upgrade (runbook in ops-upgrades).
- Contract must be audited before launch; no hot-fix path.

## Revisit when
A governance contract is designed (protocol-governance), or the validator community wants faster parameter changes.
