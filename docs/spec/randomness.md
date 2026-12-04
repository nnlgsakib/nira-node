# Randomness spec

- Spec ID: RAND
- Version: 0.3 — 2026-12-04
- Status: specified
- Mechanism skill: protocol-randomness
- Requirements covered: R-F4
- Decisions: ADR-0008, ADR-0013

## 1. Purpose and scope
Produces one seed per epoch for committee drawing, from commit-reveal among committee members (RANDAO-style, XOR-mixed). Consumer: COMM only. Value at stake: committee seats.
Not in scope: randomness for user contracts (apps must not use this seed; it becomes public at epoch end).

## 2. Actors and permissions
| Actor | Can do | Authorization |
|---|---|---|
| Seated member | Commit (for next epoch) | duty tx from `Validator.duty`, seated in current epoch |
| Committer from previous epoch | Reveal | duty tx from `Validator.duty`, had a commit for this epoch |
| SYSTEM_CALLER | FinalizeSeed via COMM | system |

## 3. State
| Name | Type | Key | Written by | Notes |
|---|---|---|---|---|
| commits | Map<(Epoch, ValidatorId), Hash> | reveal epoch, id | Commit | ≤ P-COMM-size per epoch |
| revealed | Map<(Epoch, ValidatorId), bool> | | Reveal | |
| mix | Map<Epoch, Hash> | | Reveal, FinalizeSeed | mix[e] starts as mix[e−1] |
| revealCount | Map<Epoch, uint16> | | Reveal | |

## 4. Operations
```
op Commit(caller, c: Hash)          # c = keccak256(secret || id || e+1), secret: 32 random bytes kept by the node
  auth:   caller == validators[id].duty (STAKE.idOfDuty)
  checks:
    C1  validators[id].seated == true                              → ErrNotSeated
    C2  commits[(currentEpoch + 1, id)] absent                     → ErrAlreadyCommitted
  effects:
    E1  commits[(currentEpoch + 1, id)] := c
  emits:  Committed{id, epoch: currentEpoch + 1}

op Reveal(caller, secret: Bytes32)
  auth:   caller == validators[id].duty (STAKE.idOfDuty)
  checks:
    C1  commits[(currentEpoch, id)] exists                         → ErrNoCommit
    C2  revealed[(currentEpoch, id)] == false                      → ErrAlreadyRevealed
    C3  keccak256(secret || id || currentEpoch) == commits[(currentEpoch, id)]   → ErrBadReveal
  effects:
    E1  revealed[(currentEpoch, id)] := true ; revealCount[currentEpoch] += 1
    E2  mix[currentEpoch] := mix[currentEpoch] XOR keccak256(secret || id)      # XOR ⇒ order of reveals irrelevant
  emits:  Revealed{id, epoch}
```
Binding `id` into the commit stops a copier from replaying someone else's reveal (which would cancel it out under XOR).

## 5. Hooks
```
hook FinalizeSeed(e) → seed           # inside COMM.OnEpochEnd
  bound:  ≤ P-COMM-size + P-COMM-max_change committers
  steps:
    S1  for each id with commits[(e, id)] and not revealed[(e, id)]:      # iterate committer list of e (bounded)
          STAKE.Slash(id, P-RAND-no_reveal_slash, NoReveal, tombstone = false)   # also jails
    S2  if revealCount[e] == 0: emit RandomnessDegraded(e)
    S3  seed := keccak256(mix[e] || "SEED" || chainId || e)
    S4  mix[e + 1] := mix[e] ; delete commits/revealed for e
```
Genesis: mix[0] = keccak256(genesis block hash || chainId).

## 6. Queries
| Query | Inputs | Returns | Bound |
|---|---|---|---|
| hasCommitted / hasRevealed | epoch, id | bool | O(1) |
| revealCount | epoch | uint16 | O(1) |

## 7. Parameters
| ID | Type | Default | Min | Max | Unit | Changed by | Runtime-change effect |
|---|---|---|---|---|---|---|---|
| P-RAND-no_reveal_slash | Ratio | 1% (1,000 coin) | 0% | 10% | of bond | chain upgrade | next epoch end |

## 8. Invariants
| ID | Statement | Checked by |
|---|---|---|
| INV-RAND-1 | the candidate list for the draw at end of epoch e (readyList[e]) is closed before any reveal of epoch e is accepted | test |
| INV-RAND-2 | at most one commit per (epoch, validator) and one reveal per commit | test |
| INV-RAND-3 | a reveal is accepted only if it matches the commitment | test |
| INV-RAND-4 | mix[e] is independent of the order in which reveals are included | test (permutation property) |
| INV-RAND-5 | every committer of epoch e either revealed in e or was penalised at end of e | test |

## 9. Lifecycles
```mermaid
stateDiagram-v2
  [*] --> Committed: Commit (epoch e, seated)
  Committed --> Revealed: Reveal (epoch e+1)
  Committed --> Penalised: FinalizeSeed(e+1) without reveal
```

## 10. Events and errors
| Event | Fields | When |
|---|---|---|
| Committed, Revealed | id, epoch | ops |
| RandomnessDegraded | epoch | no reveals |

| Error | Meaning |
|---|---|
| ErrNotSeated, ErrAlreadyCommitted, ErrNoCommit, ErrAlreadyRevealed, ErrBadReveal | see checks |

## 11. Interactions
| Other component | Calls / is called | Failure handling |
|---|---|---|
| COMM | FinalizeSeed called inside epoch call | revert rolls back whole transition |
| STAKE | Slash(NoReveal) | — |

## 12. Failure and adversarial cases
| Case | Actor | What they try | Response |
|---|---|---|---|
| Last-revealer bias | committee member(s) | withhold reveal after seeing others | each withheld reveal = 1 bit of choice for 1,000 coin + 24-epoch jail; k colluders get 2^k choices — bounded by K4 monitoring |
| Proposer censors reveals | proposer | drop a reveal | committee rotates proposers each block; reveal window is the whole epoch (1,800 blocks) |
| Copy a reveal | anyone | cancel someone's contribution | commit binds id |
| No one reveals | committee | | seed still changes per epoch (domain separation); RandomnessDegraded event |
| Predict seed | anyone | | seed known only at the last block of e, after readyList[e] closed |

## 13. Upgrade and migration notes
Switching to a threshold-BLS or drand source later replaces FinalizeSeed's input only; COMM unchanged (ADR-0008 revisit).

## 14. Acceptance criteria
| # | Given | When | Then |
|---|---|---|---|
| A1 | commit in e | correct reveal in e+1 | mix updated, no penalty |
| A2 | commit in e | no reveal in e+1 | slashed 1%, jailed |
| A3 | wrong secret | Reveal | ErrBadReveal |
| A4 | reveals {a,b,c} in any order | — | same mix |
| A5 | not seated | Commit | ErrNotSeated |

## 15. Open questions
- none blocking (stronger source → ADR-0008 revisit).

## Changelog
- 0.1 — initial
- 0.2 — 2026-12-04 implementation: single running mix; mix0 = keccak256("GENESIS" ‖ chainId); commitment = keccak256(abi.encodePacked(bytes32 secret, uint64 id, uint32 epoch)) (deviation 8). Code: SystemRandom.sol
- 0.3 — 2026-12-04 ADR-0013: Commit and Reveal are sent by the seated validator's node from its duty address as zero-fee duty txs (caller resolved with STAKE.idOfDuty); the secret is derived from the duty key.
