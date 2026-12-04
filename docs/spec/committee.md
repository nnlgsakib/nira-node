# Committee spec

- Spec ID: COMM
- Version: 0.4 — 2026-12-05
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
| lastDraw | Struct{epoch, seed, drawn: List<ValidatorId, ≤ P-COMM-size>} | | OnEpochEnd | audit trail; Evict draws replacements from readyList[lastDraw.epoch] with lastDraw.seed |
| evictedIn | Map<Epoch, uint> | | Evict | seats replaced mid-epoch; counts against P-COMM-max_change of that epoch |
| evictDraws | Map<Epoch, uint> | | Evict | replacement draws consumed (seed counter) |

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
          budget := P-COMM-max_change − evictedIn[e]          # seats already replaced this epoch by Evict
          need := min(budget, |forced| + |rot| + (P-COMM-size − |committee|))
          while |drawn| < need and i < n and attempt < P-COMM-max_draw_attempts:
             r := uniform(H(seed || "COMMITTEE" || chainId || e || attempt), n − i)    # rejection sampling, no modulo bias
             swap(cand[i], cand[i + r])                                              # partial Fisher-Yates in memory
             v := cand[i] ; i += 1 ; attempt += 1
             if v.status == Active and not v.seated: drawn.append(v)
    S6  Apply, respecting caps:
          (budget as in S5)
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
hook Recover(haltHeight)   # BRIDGE at InitChain of a recovery genesis (FIN §5), after it checked the signatures
  auth:   SYSTEM_CALLER                                              → ErrNotSystem
  checks: at least one Active validator                              → ErrRecovery
  effects:
    cand := [id ∈ 1..lastId : status(id) == Active]          # NOT the signers: see note below
    seed := keccak256(mix[currentEpoch] ‖ "RECOVERY" ‖ chainId ‖ haltHeight)
    next := sorted(first min(|cand|, P-COMM-size) of a partial Fisher–Yates shuffle of cand by seed)
    removed := (committee ∪ lastRemoved) \ next ; unseat removed (no jail, no slash); seat next (seatedEpoch = e+1)
  emits:  CommitteeChanged, Recovered{epoch, haltHeight, seed, seated}
  returns: consensus keys of next (BRIDGE validates V1–V4 and hands them to CometBFT)
```
Bound: lastId status reads; gas cap 200 M (one call at InitChain, not per block).

The draw uses the whole Active pool, not the signers, so the recovered state is a pure function of the state at the halt:
nodes collect recovery votes independently and may hold different valid signature sets, and every one of them must start
the same chain (found on the localnet, 2026-12-05: a committee drawn from the signers gave a late node a different
validator set). Liveness: a pool no larger than P-COMM-size is seated whole and more than 2/3 of it signed and runs the
recovered chain; from a larger pool offline validators can be drawn, Evict replaces them, and with more than 1/3 of the
draw offline the chain halts again and recovers with a new seed (new halt height).

```
hook Evict(ids: List<ValidatorId>)   # BRIDGE EndBlock of a non-epoch block, ids from STAKE.RecordSigners
  auth:   SYSTEM_CALLER                                              → ErrNotSystem
  bound:  |ids| ≤ P-COMM-size; ≤ P-COMM-max_change replacements per epoch, each ≤ P-COMM-evict_draw_attempts draws
  effects, for each id in ids while evictedIn[e] < P-COMM-max_change:
    skip unless id ∈ committee (and not already evicted in this call)
    repeat ≤ P-COMM-evict_draw_attempts:
       k := evictDraws[e]++ ; d := lastDraw.epoch
       v := readyList[d][uniform(keccak256(lastDraw.seed ‖ "EVICT" ‖ chainId ‖ e ‖ k), |readyList[d]|)]
       accept v if Active, not seated, lastAttestEpoch(v) + 1 ≥ e, not in lastRemoved (removed at the last transition or evicted this epoch: an evicted member is not drawn back before the next epoch-end draw), not added in this call
    no v ⇒ stop (the member stays: the committee never shrinks)
    committee: remove id, append v (seatedEpoch[v] := e + 1) ; id → lastRemoved (paid at epoch end for blocks signed)
    evictedIn[e] += 1 ; emit Evicted(e, id, v)
  returns: committee consensus keys (BRIDGE validates V1–V4, updates effective at h + 2)
```
An evicted member is not jailed or slashed: the seat and the rest of the epoch's rewards are the cost. The inactivity rule
(STAKE) still jails a validator that stops attesting. Why the last draw's list and seed: readyList[lastDraw.epoch] was
closed before the seed was known, so nobody can enter or leave the candidate list after seeing which draws come next; an
attacker who knocks members offline chooses only when the next draw happens, and each draw is uniform over a fixed list,
so over a sequence its expected share of replacements equals its share of that list.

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
| P-COMM-evict_after | uint64 | 150 (≈ 5 min; devnet 15) | 10 | epoch_length | consecutive missed blocks | chain upgrade | next block |
| P-COMM-evict_draw_attempts | uint16 | 16 | 1 | 64 | draws per replacement | chain upgrade | next eviction |

## 8. Invariants
| ID | Statement | Checked by |
|---|---|---|
| INV-COMM-1 | |committee| ≤ P-COMM-size | test |
| INV-COMM-2 | |committee| ≥ P-COMM-min_size after every epoch transition (genesis committee ≥ min_size) | test |
| INV-COMM-3 | committee has no duplicates; v.seated ⇔ v ∈ committee | test |
| INV-COMM-4 | per epoch, evictions included: removals ≤ P-COMM-max_change and additions ≤ P-COMM-max_change | test, Halmos `check_caps` |
| INV-COMM-5 | every added member was in readyList[e] and status Active, not seated, at draw time | test |
| INV-COMM-6 | the new committee is a pure function of (state at start of the epoch-end call, seed_e) — identical on every node | test (cross-impl replay), model |
| INV-COMM-7 | a rotation removal happens only if a replacement is added in the same transition | test |
| INV-COMM-8 | Evict never changes |committee|: every removal is paired with one addition | test (`Evict.t.sol`) |
| INV-COMM-9 | Recover's result depends only on (state at the halt, haltHeight), never on the signature set | test (`Recovery.t.sol`), localnet |

## 9. Lifecycles
Seat lifecycle:
```mermaid
stateDiagram-v2
  [*] --> Unseated
  Unseated --> Ready: accepted FIN attestation ⇒ STAKE.MarkReady (epoch e−1)
  Ready --> Seated: drawn at end of e
  Ready --> Unseated: not drawn (ready expires)
  Seated --> Unseated: OnEpochEnd removal (rotation / jailed / exiting / tombstoned)
  Seated --> Unseated: Evict (P-COMM-evict_after missed blocks in a row, replacement found)
```

## 10. Events and errors
| Event | Fields | When |
|---|---|---|
| CommitteeChanged | epoch, added[], removed[], deferred[] | OnEpochEnd |
| CommitteeUnderfilled | epoch, size, wanted | ready list too small |
| Recovered | epoch, haltHeight, seed, seated[] | Recover |
| Evicted | epoch, id, replacement | Evict |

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
| Knock members offline to steer replacements | network attacker | DoS chosen members so Evict seats its validators | replacements uniform over a list fixed before the seed; ≤ max_change per epoch shared with the transition; same exposure as downtime jailing at epoch end |
| Self-eviction to re-roll | committee member | go offline to swap its seat | loses the seat; the replacement is uniform over the pool, no gain |
| Evict on a small pool | — | | no unseated live validator in the list ⇒ member stays (no shrink); then the epoch-end downtime rule applies as before |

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
| A7 | member silent for evict_after blocks, unseated live validator in the last ready list | next block | member replaced 1:1, not jailed; chain never pauses (localnet 2026-12-05) |
| A8 | 2 evictions in an epoch, max_change 2 | epoch end | transition changes nothing (budget spent) |
| A9 | k members silent, fewer replacements available | Evict | only as many replaced as found; committee size unchanged |
| A11 | evicted member live, Active, on the list | later Evict in the same epoch | never drawn back (`test_evict_evictedNotRedrawnSameEpoch`) |
| A10 | two nodes with different valid recovery signature sets | InitChain | identical committee and app hash |

## 15. Open questions
- none blocking.

## Changelog
- 0.1 — initial
- 0.4 — 2026-12-05 Evict hook (mid-epoch replacement of members that miss P-COMM-evict_after blocks in a row), shared max_change budget per epoch (INV-COMM-4 now per epoch), INV-COMM-8/9; Recover draws from the whole Active pool (was: the signers). Tests: Evict.t.sol, Scale.t.sol (worst-case eviction), Recovery.t.sol; Halmos `check_caps` proved with the budget (mainnet profile).
- 0.3 — 2026-12-04 Recover hook for halt recovery (committee drawn from recovery signers). Tests: contracts/test/Recovery.t.sol.
- 0.2 — 2026-12-04 implementation: S6 forced removal counts drawn replacements toward min_size; pendingRemoval derived from status; contract epoch advances only on success; A3 superseded by INV-COMM-4 (≤ 33 additions/epoch) (deviations 1–4). Code: SystemCommittee.sol
