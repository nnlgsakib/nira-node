# Consensus spec

- Spec ID: CONS
- Version: 0.1 — 2026-12-04
- Status: specified
- Mechanism skill: protocol-consensus
- Requirements covered: R-N1, R-N2, R-N4
- Decisions: ADR-0001, ADR-0003, ADR-0006

## 1. Purpose and scope
Configuration and guarantees of the BFT engine run by the committee. An existing, proven BFT engine is configured, not written (stack choice: design-stack-selection).

## 2. Actors and permissions
| Actor | Can do | Authorization |
|---|---|---|
| Committee member | propose, prevote, precommit | consensus key (ed25519) |

## 3. State
Engine-internal (validator set from BRIDGE, last commit, evidence pool). Not specified here.

## 4. Operations
None.

## 5. Hooks
Per block: BRIDGE.BeginBlock / EndBlock. Validator updates take effect at h + 2.

## 6. Queries
Standard engine status / block / commit queries.

## 7. Parameters
| ID | Type | Default | Min | Max | Unit | Changed by | Runtime-change effect |
|---|---|---|---|---|---|---|---|
| P-CONS-block_time_target | Duration | 2 s | 1 s | 6 s | s | chain upgrade | next block |
| P-CONS-voting_power | uint | 1 | 1 | 1 | per validator | none (ADR-0004) | — |
| P-CONS-max_block_gas | uint64 | 30,000,000 | 10,000,000 | 100,000,000 | gas | chain upgrade | next block |
| P-CONS-max_block_bytes | uint32 | 4 MiB | 1 MiB | 16 MiB | bytes | chain upgrade | next block |
| P-CONS-evidence_max_age_blocks | Height | 604,800 (14 d) | 100,800 | < P-STAKE-unbonding_blocks | blocks | chain upgrade | new evidence |
| P-CONS-proposer_selection | Enum | engine default round-robin (equal power ⇒ uniform rotation) | — | — | — | none | — |

## 8. Invariants
| ID | Statement | Checked by |
|---|---|---|
| INV-CONS-1 | at most one committed block per height while < 1/3 of the committee is Byzantine | engine guarantee; chaos test |
| INV-CONS-2 | every validator in the set has power exactly 1 | test |
| INV-CONS-3 | P-CONS-evidence_max_age_blocks < P-STAKE-unbonding_blocks | config check at startup and in upgrade handler |
| INV-CONS-4 | block time is consensus time only; no wall-clock input to state | review |

## 9. Lifecycles
n/a.

## 10. Guarantees (stated explicitly)
- **Safety:** no two conflicting blocks committed while < 1/3 of committee seats are Byzantine (fast finality). Full finality: FIN (> 1/3 of all Active validators would have to double-attest).
- **Liveness:** blocks committed while > 2/3 of committee seats are online and honest and the network is partially synchronous.
- **Halt behaviour:** with > 1/3 of seats offline the chain halts, it does not fork. Recovery: FIN §5 halt recovery.
- Checkpoint attestations are off the block-production path (INV-FIN-5).

## 11. Interactions
| Other component | Data | Failure handling |
|---|---|---|
| BRIDGE | signers, evidence → contracts; updates ← | invalid updates never delivered |

## 12. Failure and adversarial cases
| Case | Response |
|---|---|
| > 1/3 seats offline | halt; FIN recovery |
| ≥ 1/3 seats double-sign | evidence → STAKE tombstone; FIN prevents full finality of the bad branch |
| Proposer censorship | round-robin proposer changes every block; FIN/RAND windows span many blocks |
| Long-range attack | evidence max age 14 d < unbonding 21 d; nodes state-sync from a recent finalized checkpoint (FIN `lastFinal`) |

## 13. Upgrade and migration notes
Engine parameters ship with coordinated upgrades.

## 14. Acceptance criteria
| # | Given | When | Then |
|---|---|---|---|
| A1 | 100 validators, 3 regions | load benchmark | block time ≤ 2 s p95 (R-N1) |
| A2 | 34 validators stopped | — | halt, no fork; restart of 1 ⇒ resumes |
| A3 | 25 seats rotated | epoch end | no missed blocks beyond 2 during switch |

## 15. Open questions
- none blocking; numbers confirmed by benchmark in quality-testing.

## Changelog
- 0.1 — initial
