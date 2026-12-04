# Tokenomics & rewards spec

- Spec ID: TOKEN
- Version: 0.2 — 2026-12-04
- Status: specified
- Mechanism skill: protocol-tokenomics (+ protocol-staking-validators for accounting)
- Requirements covered: R-F7
- Decisions: ADR-0007

## 1. Purpose and scope
Fixed supply 510,000,000 coin, no mint after genesis, no burn. The reserve contract (`RESERVE`) holds the reward pool, receives all fees and slashed funds, and releases a fixed fraction of its free balance each epoch to committee members (by blocks signed) and attesters (per checkpoint). Rewards accrue and are claimed (pull, no push loops).

## 2. Actors and permissions
| Actor | Can do | Authorization |
|---|---|---|
| Operator | Claim | operator tx |
| COMM / FIN / STAKE | SettleEpoch, PayAttester, receive slashes | system contracts |
| EXEC fee routing | credit fees | consensus rule (EXEC) |
| Admin wallet | ordinary holder of genesis allocation; no protocol powers | — |

## 3. State
| Name | Type | Key | Written by | Notes |
|---|---|---|---|---|
| balance(RESERVE) | Amount | | genesis, fees, slashes, Claim | native coin |
| accrued | Map<ValidatorId, Amount> | | SettleEpoch, PayAttester, Claim | liability |
| totalAccrued | Amount | | same | Σ accrued |
| epochBudget | Map<Epoch, {aPotPerCp: Amount}> | | SettleEpoch | attester budget per checkpoint of that epoch |

Genesis allocation:
| Holder | Amount | Share |
|---|---|---|
| RESERVE contract | 153,000,000 coin | 30% |
| Admin wallet | 357,000,000 coin (incl. genesis validator bonds) | 70% |
| Total | 510,000,000 coin (18 decimals) | 100% |

## 4. Operations
```
op Claim(caller)
  auth:   operator of id
  checks:
    C1  accrued[id] > 0                                         → ErrNothingToClaim
  effects:
    E1  amt := accrued[id] ; accrued[id] := 0 ; totalAccrued -= amt      # before transfer
    E2  transfer(RESERVE → validators[id].operator, amt)
  emits:  Claimed{id, amt}
```

## 5. Hooks
```
hook SettleEpoch(e)       # first step of COMM.OnEpochEnd
  bound: ≤ |committee of e| + removed members still holding signedCount (≤ 150 + 33)
  steps:
    S1  free := balance(RESERVE) − totalAccrued
    S2  release := free * P-TOKEN-release_ppb / 1e9                        # round DOWN
    S3  cPot := release * P-TOKEN-committee_share                          # round DOWN
        aPot := release − cPot
    S4  totalSigned := Σ_{v signed in e} signedCount[(e, v)]
        for each v with signedCount[(e, v)] > 0:                           # signers list of e, bounded
            accrued[v] += cPot * signedCount[(e, v)] / totalSigned         # round DOWN; dust stays in reserve
    S5  epochBudget[e+1].aPotPerCp := aPot / (P-COMM-epoch_length / P-FIN-interval)   # round DOWN
    S6  totalAccrued updated accordingly

hook PayAttester(id, height)        # from FIN.Attest
    pay := epochBudget[epoch(height)].aPotPerCp / checkpoints[height].eligible        # round DOWN; eligible snapshot at open
    accrued[id] += pay ; totalAccrued += pay
    # attestCount ≤ eligible (FIN C3) ⇒ Σ pay per checkpoint ≤ aPotPerCp ⇒ ≤ aPot per epoch (INV-TOKEN-4)

hook CreditFees(block)              # EXEC, every block
    all base fees + priority fees of the block are transferred to RESERVE (no burn)

hook ReceiveSlash(amt)              # STAKE.Slash
    funds arrive in RESERVE (no burn)
```

Release math: P-TOKEN-release_ppb = 12,027 per epoch ⇒ 1 − (1 − 12,027e-9)^8,760 ≈ 10% of free reserve per year. Year 1 ≈ 15.3 M coin plus 10% of fees received. Reserve never reaches zero (geometric decay) and fees refill it.

## 6. Queries
| Query | Inputs | Returns |
|---|---|---|
| accruedOf | id | Amount |
| freeReserve | — | Amount |
| epochBudget | epoch | struct |

## 7. Parameters
| ID | Type | Default | Min | Max | Unit | Changed by | Runtime-change effect |
|---|---|---|---|---|---|---|---|
| P-TOKEN-total_supply | Amount | 510,000,000 | — | — | coin | none (constant) | — |
| P-TOKEN-reserve_genesis | Amount | 153,000,000 (30%) | — | — | coin | genesis only | — |
| P-TOKEN-admin_genesis | Amount | 357,000,000 (70%) | — | — | coin | genesis only | — |
| P-TOKEN-decimals | uint8 | 18 | — | — | — | none | — |
| P-TOKEN-release_ppb | uint32 | 12,027 (≈ 10%/yr) | 0 | 50,000 (≈ 35%/yr) | parts per 1e9 per epoch | chain upgrade | next epoch |
| P-TOKEN-committee_share | Ratio | 70% | 50% | 90% | of release | chain upgrade | next epoch |
| P-TOKEN-fee_to_reserve | Ratio | 100% | 100% | 100% | of fees | none | — |

## 8. Invariants
| ID | Statement | Checked by |
|---|---|---|
| INV-TOKEN-1 | Σ of all native balances == 510,000,000 × 10^18 after every block (no mint, no burn) | test (block-level supply check), model |
| INV-TOKEN-2 | balance(RESERVE) ≥ totalAccrued, and totalAccrued == Σ accrued | test |
| INV-TOKEN-3 | release_e ≤ floor((balance(RESERVE) − totalAccrued) × release_ppb / 1e9) | test |
| INV-TOKEN-4 | committee payouts_e ≤ cPot_e and attester payouts over epoch e ≤ aPot_(e−1) | test |
| INV-TOKEN-5 | every fee and every slashed amount ends in RESERVE in the same block | test |

## 9. Lifecycles
Reward: `Released → Accrued → Claimed`. No expiry.

## 10. Events and errors
| Event | Fields |
|---|---|
| EpochSettled | epoch, release, cPot, aPot |
| Claimed | id, amount |

| Error | Meaning |
|---|---|
| ErrNothingToClaim | accrued is zero |

## 11. Interactions
| Other component | Calls / is called | Failure handling |
|---|---|---|
| COMM | SettleEpoch | rolled back with epoch call |
| FIN | PayAttester | 0 payout if budget absent |
| STAKE | slashed funds in; signedCount read | — |
| EXEC | fee routing | consensus rule; tested by INV-TOKEN-5 |

## 12. Failure and adversarial cases
| Case | Actor | What they try | Response |
|---|---|---|---|
| Inflate signed count | proposer | include fake signers | signer list comes from the consensus engine's commit info, not from txs |
| Rounding drain | many validators | | all divisions round down; dust stays in reserve |
| Claim reentrancy | contract operator | | state zeroed before transfer |
| Admin dumps or stakes 70% | admin | control the chain | **not prevented by protocol** — K9, Q11 |

## 13. Upgrade and migration notes
Release rate and split change only by chain upgrade (ADR-0005).

## 14. Acceptance criteria
| # | Given | When | Then |
|---|---|---|---|
| A1 | genesis | block 1 | supply == 510 M, reserve == 153 M |
| A2 | reserve free 153 M | first epoch end | release == floor(153e24 × 12,027 / 1e9) |
| A3 | 3 signers with 900/600/300 blocks | settle | cPot split 1/2, 1/3, 1/6, dust in reserve |
| A4 | tx with base + tip fee | block end | both credited to reserve; supply unchanged |
| A5 | slash 100k | | reserve +100k, supply unchanged |

## 15. Open questions
- Q11 Admin allocation: vesting / non-staking lock / multisig (blocking: no, but production-readiness item).

## Changelog
- 0.1 — initial
- 0.2 — 2026-12-04 implementation: attester pot allocated per checkpoint at open (allocateCheckpoint); committee rewards include members removed at the previous transition (deviation 9). Code: SystemReserve.sol
