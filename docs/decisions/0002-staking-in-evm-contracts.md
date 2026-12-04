# ADR-0002: Staking logic in EVM system contracts with a thin consensus bridge

- Status: accepted (2026-12-04)
- Date: 2026-12-04
- Written by: design-protocol
- Related: R-C1, R-C3, K3, K5, T5

## Context
The user requires the staking state machine in smart contracts (R-C3). But some facts only exist in the consensus engine (who signed, double-sign evidence, block height) and the consensus engine only accepts validator updates from native code. Something native must connect the two.

## Options considered
| Option | Pros | Cons |
|---|---|---|
| A. Native staking module, EVM wrapper (precompile) | Battle-tested, little new code | Logic is native, not in contracts; brings delegation, ranking by stake — the opposite of R-C3/ADR-0004 |
| B. Contracts are source of truth; thin native bridge does system calls in and reads committee out | Matches R-C3; logic readable/testable in Solidity; bridge is small (~few hundred lines) | System calls must be gas-bounded and failure-safe; contract bug can halt chain unless bridge validates output |
| C. All logic native, EVM only for users | Simplest consensus integration | Violates R-C3 |

## Decision
Option B. The bridge is deliberately dumb: it passes facts in, reads a committee out, validates it, and on any error keeps the previous committee.

## Consequences
- Staking rules change by changing Solidity, shipped via chain upgrade (ADR-0005).
- Bridge must enforce: fixed gas per system call; revert never aborts the block; output set validated (non-empty, unique well-formed keys, ≤ size, ≤ 1/3 power change per epoch).
- Native staking/distribution/slashing modules of the framework are not used for validator selection; whether to keep them for anything is a stack question.
- Contracts live at fixed predeployed addresses in genesis; only the bridge may call system entry points (caller check on a reserved system address).
- Follow-up: protocol-state-execution defines system-call interface and gas limits.

## Revisit when
Bridge complexity exceeds ~1,000 lines, or audit finds system-call semantics unsafe.
