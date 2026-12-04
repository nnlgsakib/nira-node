# ADR-0001: Sovereign PoS L1

- Status: accepted
- Date: 2026-12-04
- Written by: design-protocol
- Related: R-F1, R-F4, R-C1, R-C3

## Context
The user wants their own validator set in which anyone bonding a fixed amount participates, with the validator logic itself in EVM contracts. Own validators are the core of the product, not a side feature.

## Options considered
| Option | Pros | Cons |
|---|---|---|
| Contracts on an existing chain | No security to bootstrap | Cannot have own validators or consensus; fails R-F1/R-F4 |
| Rollup / L2 | Cheap, inherits L1 security | Sequencer model, not a validator set; fails R-F4 |
| Shared-security appchain (ICS, restaking) | Borrowed security | Provider's validators, not "anyone who bonds"; fails R-F1 |
| Sovereign PoS L1 | Own validators, own consensus, full control | Must bootstrap security budget and validator ecosystem |

## Decision
Sovereign PoS L1: own validator set is the product requirement; no lower rung satisfies it.

## Consequences
- Full control of validator rules, fees and issuance.
- Security = value of bonds in the committee; low token value early means low security (K1).
- We operate every layer: node software, RPC, explorers, upgrades.

## Revisit when
The project decides validators are not core (then a rollup is far cheaper).
