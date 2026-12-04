# Consensus bridge spec

- Spec ID: BRIDGE
- Version: 0.3 — 2026-12-05
- Status: specified
- Mechanism skill: protocol-state-execution
- Requirements covered: R-C3, R-F4, R-F6
- Decisions: ADR-0002

## 1. Purpose and scope
The only native (non-EVM) validator logic. Each block it passes consensus facts into the system contracts; at the last block of each epoch it calls the epoch transition, validates the returned committee, and hands validator updates to the consensus engine. It never decides who validates.

## 2. Actors and permissions
| Actor | Can do | Authorization |
|---|---|---|
| Consensus engine | provides signer list, evidence, height | in-process |
| Bridge | calls system entry points as SYSTEM_CALLER | reserved address with no private key; user txs from it are rejected by EXEC |

## 3. State (native, consensus state)
| Name | Type | Written by | Notes |
|---|---|---|---|
| currentSet | List<(PubKey<ed25519>, power = 1), ≤ 150> | EndBlock | what the consensus engine runs with |
| lastSystemCallError | Option<(height, String<256>)> | Begin/EndBlock | observability only |
| failedEpochTransitions | uint32 | EndBlock | metric |

## 4. Operations
None user-facing.

## 5. Hooks
```
hook BeginBlock(h, lastCommitSigners: List<consAddr>, evidence: List<Evidence>)
  bound: gas ≤ P-BRIDGE-block_gas (separate from user block gas, not charged to anyone)
  steps:
    S1  due := call STAKING.RecordSigners(h, lastCommitSigners, lastCommitAbsent) as SYSTEM_CALLER
        # absent = BlockIDFlagAbsent only; a nil vote still proves the node is up
    S2  call STAKING.ApplyEvidence(first P-BRIDGE-max_evidence_per_block of evidence)   # rest stays queued natively, next blocks
    S3  if (h − 1) % P-FIN-interval == 0: call FINALITY.OpenCheckpoint(h − 1)
    each call: on revert / out-of-gas ⇒ roll back that call only, record lastSystemCallError, continue the block

hook EndBlock(h)
  steps:
    S1  if h % P-COMM-epoch_length != 0:
          if due empty: return no updates
          keys := call COMMITTEE.Evict(due) with gas ≤ P-BRIDGE-epoch_gas; validate V1–V4 as in S3
          any failure: roll back, record the error, return no updates ; else S4–S5 with keys
    S2  keys := call COMMITTEE.OnEpochEnd(epoch(h)) with gas ≤ P-BRIDGE-epoch_gas
        on revert / out-of-gas: roll back, failedEpochTransitions += 1, return no updates (previous committee stays)
    S3  validate keys:
          V1 1 ≤ |keys| ≤ P-COMM-size
          V2 every key 32 bytes and decodes to a valid ed25519 point
          V3 no duplicates
          V4 |currentSet \ keys| ≤ P-COMM-max_change and |keys \ currentSet| ≤ P-COMM-max_change
        any failure: roll back the whole OnEpochEnd state, failedEpochTransitions += 1, return no updates
    S4  updates := (removed keys with power 0) ++ (added keys with power 1)   # ordered by key bytes
    S5  currentSet := keys ; return updates to consensus engine (effective at h + 2)
```
Evidence passed in S2 has already been verified by the consensus engine (signatures, age ≤ P-CONS-evidence_max_age_blocks).

## 6. Queries
| Query | Returns |
|---|---|
| bridge status | currentSet, lastSystemCallError, failedEpochTransitions |

## 7. Parameters
| ID | Type | Default | Min | Max | Unit | Changed by | Runtime-change effect |
|---|---|---|---|---|---|---|---|
| P-BRIDGE-block_gas | uint64 | 3,000,000 | 1,000,000 | 10,000,000 | gas | chain upgrade | next block |
| P-BRIDGE-epoch_gas | uint64 | 30,000,000 | 10,000,000 | 100,000,000 | gas | chain upgrade | next epoch |
| P-BRIDGE-max_evidence_per_block | uint16 | 16 | 1 | 64 | items | chain upgrade | next block |

## 8. Invariants
| ID | Statement | Checked by |
|---|---|---|
| INV-BRIDGE-1 | every update sent to the consensus engine yields a set that is non-empty, ≤ P-COMM-size, unique, well-formed ed25519, power 1 each | test, fuzz |
| INV-BRIDGE-2 | a failing system call never aborts or halts block production | test (inject reverts, out-of-gas) |
| INV-BRIDGE-3 | system entry points accept only SYSTEM_CALLER; no tx can be signed by SYSTEM_CALLER | test |
| INV-BRIDGE-4 | after a successful epoch transition, currentSet == COMMITTEE.getCommittee() keys | test |
| INV-BRIDGE-5 | system-call gas never counts toward user block gas nor charges any account | test |

## 9. Lifecycles
n/a.

## 10. Events and errors
Native log/metric `system_call_failed{hook, height, reason}`; EVM event `CommitteeChanged` comes from COMM.

## 11. Interactions
| Other component | Calls / is called | Failure handling |
|---|---|---|
| CONS | receives signers/evidence; returns updates | invalid output never reaches CONS |
| STAKE / COMM / FIN | system calls | per-call rollback |

## 12. Failure and adversarial cases
| Case | Actor | What they try | Response |
|---|---|---|---|
| Contract bug returns bad set | — | | V1–V4 reject, previous set kept |
| Gas bomb via user-created state | users | make epoch call exceed gas | all loops bounded by params; epoch gas cap; failure keeps previous set |
| Spoof system caller | user | call OnEpochEnd | caller check; SYSTEM_CALLER has no key |
| Evidence flood | attacker | | per-block cap, queue drains over blocks |

## 13. Upgrade and migration notes
Bridge logic is node code: changes ship in coordinated upgrades with the contract code (ADR-0005).

## 14. Acceptance criteria
| # | Given | When | Then |
|---|---|---|---|
| A1 | OnEpochEnd reverts | epoch end | chain continues with old set, failedEpochTransitions = 1 |
| A2 | contract returns duplicate keys | epoch end | rejected, old set |
| A3 | contract returns 40 new keys | epoch end | rejected (max_change) |
| A4 | RecordSigners out of gas | block | block committed, error recorded |
| A5 | tx from SYSTEM_CALLER address | mempool | rejected |

## 15. Open questions
- none.

## Changelog
- 0.1 — initial
- 0.3 — 2026-12-05 BeginBlock passes the absent signers and keeps the ids due; EndBlock of a non-epoch block calls COMMITTEE.Evict (same V1–V4 checks). Recovery quorum adds more than 1/3 of the committee at the halt.
- 0.2 — 2026-12-04 implementation: InitGenesis calls COMMITTEE.initGenesis (contract is the source of the genesis set); evidence chunked 16 per call (deviation 10). Code: chain/x/sysvalset
