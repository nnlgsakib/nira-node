# Committee spec

- Spec ID: COMM
- Version: 0.3 — 2026-12-04
- Status: specified
- Mechanism skill: protocol-staking-validators (+ protocol-randomness for the seed)
- Requirements covered: R-F2, R-F4, R-N2, R-N3
- Decisions: ADR-0003, ADR-0008

## 1. Purpose and scope
Holds the current committee (the consensus validator set) and runs the epoch transition: settle staking, remove members, draw replacements from the ready list using the epoch seed, hand the new committee to the bridge.
Not in scope: producing the seed (RAND), validating the output for the consensus engine (BRIDGE).

## 2. Actors and permissions
| Actor | Can do | Authorization |
|---|---|---|
| SYSTEM_CALLER | OnEpochEnd | system address only |
| Anyone | queries | — |

## 3. State
| Name | Type (with bounds) | Key | Written by | Notes |
|---|---|---|---|---|
| currentEpoch | Epoch | | OnEpochEnd | epoch e covers heights [e·L + 1, (e+1)·L], L = P-COMM-epoch_length |
| committee | List<ValidatorId, ≤ P-COMM-size> | seat index | OnEpochEnd | ordered by seatedEpoch asc, then id asc |
| seatedEpoch | Map<ValidatorId, Epoch> | | OnEpochEnd | epoch the member was seated |
| pendingRemoval | List<ValidatorId, ≤ P-COMM-size> | | OnEpochEnd | removals deferred by caps |
| lastDraw | Struct{epoch, seed, drawn: List<ValidatorId, ≤ P-COMM-size>} | | OnEpochEnd | audit trail |

## 4. Operations
None user-facing.

## 5. Hooks
```
hook OnEpochEnd(e)     # SYSTEM_CALLER, last block of epoch e, one system call, gas ≤ P-BRIDGE-epoch_gas
  bound:  ≤ P-COMM-max_draw_attempts draws + O(P-COMM-size) member scans + STAKE/RAND/TOKEN epoch work
  steps:
    S1  TOKEN.SettleEpoch(e)             # pay committee rewards for e from signedCount (before membership changes)
    S2  STAKE.OnEpochEnd_Stake(e)        # downtime jailing, activations, exits
    S3  RAND.FinalizeSeed(e) → seed      # also penalises missing reveals
    S4  Removal candidates, in priority order (each list sorted by seatedEpoch asc, id asc):
          R1 pendingRemoval from earlier epochs
          R2 members with status Tombstoned
          R3 members with status Jailed
          R4 members with status Exiting
          R5 rotation: the P-COMM-rotation longest-seated Active members
        forced := R1 ∪ R2 ∪ R3 ∪ R4 ; rot := R5
    S5  Draw replacements:
          cand := STAKE.readyList[e]     # built during e−1, before any reveal of e (INV-RAND-1)
          n := |cand| ; i := 0 ; attempt := 0 ; drawn := []
          need := |forced| + |rot| + (P-COMM-size − |committee|)
          while |drawn| < need and i < n and attempt < P-COMM-max_draw_attempts:
             r := uniform(H(seed || "COMMITTEE" || chainId || e || attempt), n − i)    # rejection sampling, no modulo bias
             swap(cand[i], cand[i + r])                                              # partial Fisher-Yates in memory
             v := cand[i] ; i += 1 ; attempt += 1
             if v.status == Active and not v.seated: drawn.append(v)
    S6  Apply, respecting caps:
          budget := P-COMM-max_change
          remove forced members in priority order while budget > 0 and |committee| − 1 ≥ P-COMM-min_size; budget −= 1 each
          remove rot members only while a drawn replacement remains unused and budget > 0; budget −= 1 each
          add drawn members while |committee| < P-COMM-size and additions ≤ P-COMM-max_change
          forced members not removed → pendingRemoval (R1 next epoch)
          for removed: seated := false ; for added: seated := true, seatedEpoch := e + 1
    S7  lastDraw := {e, seed, drawn added} ; currentEpoch := e + 1
    S8  return committee consensus keys to BRIDGE (BRIDGE validates, INV-BRIDGE-1)

pure uniform(x: Hash, n) → [0, n):
    limit := floor(2^256 / n) * n ; y := x
    while y ≥ limit: y := keccak256(y)        # terminates with probability 1; expected < 2 iterations
    return y mod n
```

If the ready list is smaller than `need`, the committee keeps the rotation members (no forced rotation without a replacement) and stays below size until more validators signal ready. If the pool is ≤ P-COMM-size and all are ready, every Active validator is seated (plain BFT).

```
hook Recover(haltHeight, signers: List<ValidatorId> ascending, distinct)   # BRIDGE at InitChain of a recovery genesis (FIN §5)
  auth:   SYSTEM_CALLER                                              → ErrNotSystem
  checks: signers strictly ascending; at least one Active signer     → ErrRecovery
  effects:
    cand := [id ∈ signers : status(id) == Active]
    seed := keccak256(mix[currentEpoch] ‖ "RECOVERY" ‖ chainId ‖ haltHeight)
    next := sorted(first min(|cand|, P-COMM-size) of a partial Fisher–Yates shuffle of cand by seed)
    removed := (committee ∪ lastRemoved) \ next ; unseat removed (no jail, no slash); seat next (seatedEpoch = e+1)
  emits:  CommitteeChanged, Recovered{epoch, haltHeight, seed, seated}
  returns: consensus keys of next (BRIDGE validates V1–V4 and hands them to CometBFT)
```
Bound: |signers| ≤ activeCount; gas cap 200 M (one call at InitChain, not per block).

## 6. Queries
| Query | Inputs | Returns | Bound |
|---|---|---|---|
| getCommittee | — | List<(id, consPubKey)> | ≤ 150 |
| isSeated | id | bool | O(1) |
| epochOf | height | Epoch | O(1) |
| lastDraw | — | struct | ≤ 150 |

## 7. Parameters
| ID | Type | Default | Min | Max | Unit | Changed by | Runtime-change effect |
|---|---|---|---|---|---|---|---|
| P-COMM-size | uint16 | 100 | 4 | 150 | seats | chain upgrade | committee grows/shrinks over following epochs within max_change |
| P-COMM-rotation | uint16 | 25 | 0 | floor(size/3) | seats/epoch | chain upgrade | next epoch end |
| P-COMM-max_change | uint16 | 33 | 1 | floor(size/3) | seats/epoch | chain upgrade | next epoch end |
| P-COMM-min_size | uint16 | 4 | 4 | size | seats | chain upgrade | next epoch end |
| P-COMM-max_draw_attempts | uint16 | 200 | size | 4 × size | draws | chain upgrade | next epoch end |
| P-COMM-epoch_length | uint32 | 1,800 (≈ 1 h) | 300 | 14,400 | blocks | chain upgrade (at an epoch boundary) | must stay a multiple of P-FIN-interval |

## 8. Invariants
| ID | Statement | Checked by |
|---|---|---|
| INV-COMM-1 | |committee| ≤ P-COMM-size | test |
| INV-COMM-2 | |committee| ≥ P-COMM-min_size after every epoch transition (genesis committee ≥ min_size) | test |
| INV-COMM-3 | committee has no duplicates; v.seated ⇔ v ∈ committee | test |
| INV-COMM-4 | per transition: removals ≤ P-COMM-max_change and additions ≤ P-COMM-max_change | test |
| INV-COMM-5 | every added member was in readyList[e] and status Active, not seated, at draw time | test |
| INV-COMM-6 | the new committee is a pure function of (state at start of the epoch-end call, seed_e) — identical on every node | test (cross-impl replay), model |
| INV-COMM-7 | a rotation removal happens only if a replacement is added in the same transition | test |

## 9. Lifecycles
Seat lifecycle:
```mermaid
stateDiagram-v2
  [*] --> Unseated
  Unseated --> Ready: accepted FIN attestation ⇒ STAKE.MarkReady (epoch e−1)
  Ready --> Seated: drawn at end of e
  Ready --> Unseated: not drawn (ready expires)
  Seated --> Unseated: OnEpochEnd removal (rotation / jailed / exiting / tombstoned)
```

## 10. Events and errors
| Event | Fields | When |
|---|---|---|
| CommitteeChanged | epoch, added[], removed[], deferred[] | OnEpochEnd |
| CommitteeUnderfilled | epoch, size, wanted | ready list too small |
| Recovered | epoch, haltHeight, seed, seated[] | Recover |

| Error | Raised by | Meaning |
|---|---|---|
| ErrNotSystem | OnEpochEnd, Recover | caller ≠ SYSTEM_CALLER |
| ErrRecovery | Recover | signers not ascending/distinct, or none Active |

## 11. Interactions
| Other component | Calls / is called | Data | Failure handling |
|---|---|---|---|
| BRIDGE | called OnEpochEnd; returns keys | committee | any revert/out-of-gas rolls back S1–S7; bridge keeps previous set, retries next epoch end |
| STAKE | calls OnEpochEnd_Stake; reads readyList, status | | rolled back with the whole call |
| RAND | calls FinalizeSeed | seed | zero reveals ⇒ degraded seed + event (RAND) |
| TOKEN | calls SettleEpoch | | |

## 12. Failure and adversarial cases
| Case | Actor | What they try | Response |
|---|---|---|---|
| Choose readiness after seeing the seed | pool member | only enter when lucky | readyList[e] closed at end of e−1; seed only known at end of e |
| Grind the seed | committee members | withhold reveals | RAND penalties; see RAND §12 |
| Mass jailing to swing the set | attacker | change > 1/3 power in one step | max_change 33; rest deferred |
| Empty ready list | — | | committee kept, CommitteeUnderfilled event |
| Gas blowup | many ready validators | huge readyList | draws bounded by max_draw_attempts; list read lazily (O(attempts) reads, no full copy) |

## 13. Upgrade and migration notes
Changing size/epoch length is done at an epoch boundary in the upgrade handler. Committee storage is append-only layout.

## 14. Acceptance criteria
| # | Given | When | Then |
|---|---|---|---|
| A1 | 100 seated, 500 ready | epoch end | 25 longest-seated leave, 25 drawn join |
| A2 | 40 seated jailed | epoch end | 33 removed, 7 deferred to pendingRemoval |
| A3 | 50 Active, all ready, empty committee | genesis + first epoch end | all 50 seated (size cap not reached) |
| A4 | ready list empty | epoch end | no rotation removals; forced removals still respect min_size |
| A5 | same state + seed on two implementations | epoch end | identical committee (INV-COMM-6) |
| A6 | 10,000 seeds | draw | each ready validator's selection frequency within chi-square bounds of uniform |

## 15. Open questions
- none blocking.

## Changelog
- 0.1 — initial
- 0.3 — 2026-12-04 Recover hook for halt recovery (committee drawn from recovery signers). Tests: contracts/test/Recovery.t.sol.
- 0.2 — 2026-12-04 implementation: S6 forced removal counts drawn replacements toward min_size; pendingRemoval derived from status; contract epoch advances only on success; A3 superseded by INV-COMM-4 (≤ 33 additions/epoch) (deviations 1–4). Code: SystemCommittee.sol
