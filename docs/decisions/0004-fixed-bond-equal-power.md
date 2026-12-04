# ADR-0004: Fixed bond, equal voting power, no delegation

- Status: accepted
- Date: 2026-12-04
- Written by: design-protocol
- Related: R-F1, R-F3, ADR-0003

## Context
User wants a simple PoS: lock a fixed amount, become a validator, no delegation.

## Options considered
| Option | Pros | Cons |
|---|---|---|
| Fixed bond, equal power | Simplest; uniform random selection; no stake-ranking games | Large holders split into many validators (sybil is fine: each costs a full bond) |
| Minimum bond, power ∝ stake | Uses idle capital | Power concentration; complex selection weighting |

## Decision
Exactly `P-STAKE-bond` per validator, voting power 1 each, no delegation.

## Consequences
- One operator with N bonds = N validators; security accounting is in bonds, not operators.
- Bond amount is a security parameter (Q2): total committee value at risk = 100 × bond.
- Changing bond later requires migrating existing validators (top-up or partial refund) via chain upgrade.

## Revisit when
Users demand delegation or pooled staking (could be built as third-party contracts on top).
