# Staking spec

- Spec ID: STAKE
- Version: 0.6 — 2026-12-10
- Status: specified
- Mechanism skill: protocol-staking-validators
- Requirements covered: R-F1, R-F2, R-F3, R-F5, R-F6, R-C3
- Decisions: ADR-0002, ADR-0004, ADR-0005, ADR-0013

## 1. Purpose and scope
Validator registry: register with a fixed bond and a duty address, readiness (from attestations), exit, unbond, withdraw, rotate consensus key, jail/unjail, slash on evidence. Lives in the EVM state as a system contract (`STAKING`).
Not in scope: committee drawing (COMM), randomness (RAND), checkpoint attestations (FIN), reward amounts (TOKEN).

## 2. Actors and permissions
| Actor | Can do | Authorization |
|---|---|---|
| Operator | register, setDuty, requestExit, withdraw, rotateKey, unjail (with top-up) | tx signed by operator account (`msg.sender`) |
| Duty address (node) | unjailByDuty; RAND commit/reveal; FIN attest | zero-fee duty tx run from the duty address (ADR-0013) |
| Anyone | queries | — |
| SYSTEM_CALLER (bridge) | recordSigners, applyEvidence | reserved system address (BRIDGE spec), never a user key |
| FIN / RAND components | slash, jail; FIN: markReady | internal call from fixed system contract addresses |

## 3. State
| Name | Type (with bounds) | Key | Written by | Notes |
|---|---|---|---|---|
| validators | Map<ValidatorId, Validator> | id (uint64, sequential from 1) | register, hooks | bound: ≤ supply / bond ≤ 5,100 ever active; entries never deleted |
| Validator.operator | Address | | register | receives withdrawals and rewards |
| Validator.consPubKey | PubKey<ed25519> (32 bytes) | | register, rotateKey | |
| Validator.bond | Amount | | register, slash, unjail | == P-STAKE-bond while Pending/Active/Seated |
| Validator.status | Enum{Pending, Active, Jailed, Exiting, Unbonding, Withdrawn, Tombstoned} | | ops, hooks | see §9 |
| Validator.seated | bool | | COMM.OnEpochEnd | true while in committee |
| Validator.activationEpoch | Epoch | | register | registration epoch + 1 |
| Validator.duty | Address | | register, setDuty | node duty key address; never the operator, never reused |
| Validator.activeSince | Height | | activation, Unjail | height status last became Active (FIN eligibility) |
| Validator.jailedUntilEpoch | Epoch | | jail | |
| Validator.unbondEndHeight | Height | | exit processing | |
| Validator.lastKeyRotationEpoch | Epoch | | rotateKey | |
| operatorOf | Map<Address, ValidatorId> | operator | register | one validator per operator address (many addresses per person allowed) |
| keyOwner | Map<Hash(consPubKey), ValidatorId> | sha256 of key | register, rotateKey | never deleted ⇒ keys never reused (INV-STAKE-3) |
| consAddrOwner | Map<Bytes20, ValidatorId> | consensus address = first 20 bytes of sha256(consPubKey) | register, rotateKey | maps consensus signer → validator; never deleted |
| dutyOwner | Map<Address, ValidatorId> | duty address | register, setDuty | never deleted ⇒ duty addresses never reused |
| dutyRetiredAt | Map<Address, Height> | duty address | setDuty | height an address stopped being current (double-attest attribution) |
| dutyBoundAt | Map<Address, Height> | duty address | register, setDuty | height an address was bound; signatures for earlier heights are not attributable |
| readyList | Map<Epoch, List<ValidatorId, ≤ 5,100>> | draw epoch | markReady | built during epoch d−1 for draw at end of d; pruned after use |
| readyMark | Map<(ValidatorId, Epoch), bool> | | markReady | prevents duplicates |
| signedCount | Map<(Epoch, ValidatorId), uint32> | | recordSigners | blocks signed per epoch |
| activeCount | uint32 | | ops, hooks | number of validators with status Active |
| exitQueue | List<ValidatorId, ≤ 5,100> | | requestExit | processed at epoch end |

## 4. Operations
```
op Register(caller, consPubKey: PubKey<ed25519>, pop: Sig<ed25519>, duty: Address, dutyPop: Sig<secp256k1>)  payable
  auth:   caller signs
  checks:
    C1  msg.value == P-STAKE-bond                                 → ErrWrongBond
    C2  operatorOf[caller] absent and dutyOwner[caller] absent     → ErrOperatorExists
    C3  len(consPubKey) == 32 and is a valid ed25519 point         → ErrBadKey
    C4  keyOwner[sha256(consPubKey)] absent                        → ErrKeyUsed
    C5  ed25519_verify(consPubKey, "REGISTER"||chainId||caller, pop)  → ErrBadPoP
    C6  ecrecover(keccak256("nira-duty-key-v1"||chainId||caller), dutyPop) == duty (OZ ECDSA, low-s) → ErrBadDuty
    C7  duty ≠ 0, duty ≠ caller, dutyOwner[duty] and operatorOf[duty] absent → ErrBadDuty
  effects:
    E1  id := nextId ; nextId += 1
    E2  validators[id] := {operator: caller, consPubKey, bond: msg.value, status: Pending,
                           seated: false, activationEpoch: currentEpoch + 1}
    E3  operatorOf[caller] := id ; keyOwner[sha256(consPubKey)] := id ; consAddrOwner[consAddr(consPubKey)] := id
    E4  v.duty := duty ; dutyOwner[duty] := id
  emits:  Registered{id, operator, consPubKey, activationEpoch}, DutyChanged{id, duty}
  cost:   O(1), 6 storage writes; ed25519 verify via execution-layer precompile (EXEC, Q14)

op MarkReady(id)                       # replaces SignalReady (ADR-0013)
  auth:   internal only: FIN.Attest, after an accepted attestation
  checks (no-op if any fails, never reverts):
    v.status == Active ; v.seated == false ; readyMark[(id, currentEpoch + 1)] == false
  effects:
    E1  readyList[currentEpoch + 1].append(id) ; readyMark[(id, currentEpoch + 1)] := true
  emits:  Ready{id, drawEpoch: currentEpoch + 1}
  cost:   O(1), 2 storage writes

op SetDuty(caller, duty: Address, dutyPop: Bytes)
  auth:   operator
  checks:
    C1  v.status ≠ Withdrawn and not tombstoned                     → ErrNotValidator
    C2  as Register C6 and C7                                       → ErrBadDuty
  effects:
    E1  dutyRetiredAt[v.duty] := blockHeight ; v.duty := duty ; dutyOwner[duty] := id ; dutyBoundAt[duty] := blockHeight
  emits:  DutyChanged{id, duty}

op RequestExit(caller)
  auth:   operator
  checks:
    C1  v.status ∈ {Pending, Active, Jailed}                       → ErrCannotExit
  effects:
    E1  v.status := Exiting ; if was Active: activeCount -= 1
    E2  exitQueue.append(id)
  emits:  ExitRequested{id, epoch}
  cost:   O(1)

op Withdraw(caller)
  auth:   operator
  checks:
    C1  v.status == Unbonding                                      → ErrNotUnbonding
    C2  blockHeight ≥ v.unbondEndHeight                            → ErrStillUnbonding
  effects:
    E1  amt := v.bond ; v.bond := 0 ; v.status := Withdrawn        # state before transfer (reentrancy)
    E2  transfer(STAKING → caller, amt)
  emits:  Withdrawn{id, amt}
  cost:   O(1)

op RotateKey(caller, newKey: PubKey<ed25519>, pop: Sig<ed25519>)
  auth:   operator
  checks:
    C1  v.status ∈ {Pending, Active}                               → ErrCannotRotate
    C2  v.seated == false                                          → ErrSeated
    C3  currentEpoch ≥ v.lastKeyRotationEpoch + P-STAKE-key_rotation_cooldown   → ErrCooldown
    C4  newKey valid ed25519, keyOwner[sha256(newKey)] absent      → ErrBadKey / ErrKeyUsed
    C5  ed25519_verify(newKey, "ROTATE"||chainId||caller, pop)     → ErrBadPoP
  effects:
    E1  v.consPubKey := newKey ; keyOwner[sha256(newKey)] := id ; consAddrOwner[consAddr(newKey)] := id
    E2  v.lastKeyRotationEpoch := currentEpoch                     # old key stays mapped ⇒ evidence on old key still slashes
  emits:  KeyRotated{id, newKey}
  cost:   O(1)

op Unjail(caller)  payable
  auth:   operator
  checks:
    C1  v.status == Jailed                                         → ErrNotJailed
    C2  currentEpoch ≥ v.jailedUntilEpoch                          → ErrStillJailed
    C3  v.bond + msg.value == P-STAKE-bond                         → ErrWrongTopUp   # top-up after a partial slash
  effects:
    E1  v.bond := P-STAKE-bond ; v.status := Active ; v.activeSince := blockHeight ; activeCount += 1
  emits:  Unjailed{id}
  cost:   O(1)

op UnjailByDuty(caller)                 # zero-fee duty tx from the node (ADR-0013)
  auth:   caller == v.duty (current duty address)                  → ErrNotValidator
  checks: as Unjail with msg.value = 0, so only a slash-free jail (bond still full) qualifies
  effects/emits: as Unjail

op ReportInactive(id)                   # permissionless; same rule as hook step S1b, for ids the sweep has not reached
  checks: e := currentEpoch ; e > 0 and Inactive(id, e − 1)        → ErrNotInactive
  effects: Slash(id, 0, Inactivity, tombstone = false)             # jail only

op Slash(target: ValidatorId, fraction: Ratio, kind: Enum{DoubleSign, DoubleAttest, Downtime, NoReveal, Inactivity}, tombstone: bool)
  auth:   internal only (applyEvidence, FIN.ReportDoubleAttest, RAND hook, OnEpochEnd, ReportInactive)
  checks:
    C1  v.status ∉ {Withdrawn, Tombstoned}                         → no-op (idempotent)
  effects:
    E1  amt := v.bond * fraction                                   # round UP (protocol favour), capped at v.bond
    E2  v.bond -= amt ; transfer(STAKING → RESERVE, amt)           # no burn: supply constant (INV-TOKEN-1)
    E3  if tombstone: v.status := Tombstoned ; exitQueue.append(id) if remaining bond > 0
        else if v.status ∈ {Active, Pending}: Jail(v)
  emits:  Slashed{id, kind, amt, tombstone}

op Jail(v)   (internal)
  effects: if v.status == Active: activeCount -= 1
           v.status := Jailed ; v.jailedUntilEpoch := currentEpoch + P-STAKE-jail_epochs
  emits:   Jailed{id, untilEpoch}
```

## 5. Hooks
```
hook RecordSigners(height, signerConsAddrs, absentConsAddrs) → due: List<ValidatorId>   # called by BRIDGE each block
  bound:  |signers| + |absent| ≤ P-COMM-size + P-COMM-max_change lookups; one slot write per signer
  steps:
    for a in signerConsAddrs: id := consAddrOwner[a]; if present: signedCount[(currentEpoch, id)] += 1 ; v.lastSigned := block.number
    for a in absentConsAddrs: id := consAddrOwner[a]; if present and v.seated and block.number ≥ v.lastSigned + P-COMM-evict_after: due.append(id)
  (seating sets lastSigned := block.number, so a new member's streak starts at its seat)

hook ApplyEvidence(evList: List<(consAddr, height, kind), ≤ P-BRIDGE-max_evidence_per_block>)   # evidence already verified by consensus engine
  steps:
    for ev in evList: id := consAddrOwner[ev.consAddr]; if present:
       Slash(id, P-STAKE-slash_double_sign, DoubleSign, tombstone = true)

hook OnEpochEnd_Stake(e)          # called by COMM.OnEpochEnd before drawing
  bound:  |committee| + |exitQueue| + |pending activations| ≤ 5,100 + 150
  steps:
    S1  Downtime: for each member m seated for all of epoch e:
          if signedCount[(e, m)] < P-COMM-epoch_length * P-STAKE-min_signed_ratio:   # round DOWN threshold
             Slash(m, P-STAKE-slash_downtime, Downtime, tombstone = false)   # 0% default ⇒ jail only
    S1b Inactivity (Q18): check at most P-STAKE-inactivity_scan ids from a wrapping cursor over 1..lastId;
          jail (0%, kind Inactivity) every id with Inactive(id, e).
        Inactive(id, e) := first := e + 1 − P-STAKE-inactivity_epochs ;
          v.status == Active ∧ v.activeSince ≤ first · epoch_length ∧ lastAttestEpoch[id] < first
          ∧ FIN.lastFinal > first · epoch_length        # a checkpoint finalized inside the window
        The finality guard keeps a systemic failure (attestation path broken for everyone) from jailing the
        whole pool: without finality nobody is inactive. lastAttestEpoch[id] is set by MarkReady (FIN).
    S2  Activation: validators with status Pending and activationEpoch == e+1 → Active, activeSince := blockHeight; activeCount += 1
        (iterated via an index list built at register; bounded by registrations in e)
    S3  Exits: for id in exitQueue where v.seated == false:
          v.status := Unbonding ; v.unbondEndHeight := blockHeight + P-STAKE-unbonding_blocks ; remove from exitQueue
        (seated exiting members are removed by COMM first, then processed next epoch end)
    S4  delete readyList[e] (used), signedCount for epoch e−2 (rewards for e already settled)
```

## 6. Queries
| Query | Inputs | Returns | Bound |
|---|---|---|---|
| getValidator | id | Validator | O(1) |
| validatorByOperator | address | id | O(1) |
| validatorByConsAddr | bytes20 | id | O(1) |
| listValidators | offset, limit ≤ 200 | page | paginated |
| readyListFor | epoch, offset, limit ≤ 200 | ids | paginated |
| activeCount | — | uint32 | O(1) |

## 7. Parameters
| ID | Type | Default | Min | Max | Unit | Changed by | Runtime-change effect |
|---|---|---|---|---|---|---|---|
| P-STAKE-bond | Amount | 100,000 coin | 10,000 coin | 1,000,000 coin | coin (18 dec) | chain upgrade | existing validators must be migrated in the upgrade (top-up or refund) |
| P-STAKE-unbonding_blocks | Height | 907,200 (21 d @ 2 s) | 302,400 | 2,592,000 | blocks | chain upgrade | applies to new exits only |
| P-STAKE-slash_double_sign | Ratio | 100% | 5% | 100% | of bond | chain upgrade | new evidence only |
| P-STAKE-slash_downtime | Ratio | 0% | 0% | 5% | of bond | chain upgrade | new offences only |
| P-STAKE-min_signed_ratio | Ratio | 50% | 5% | 95% | of epoch blocks | chain upgrade | next epoch end |
| P-STAKE-jail_epochs | Epoch | 24 (≈ 1 d) | 1 | 720 | epochs | chain upgrade | new jailings only |
| P-STAKE-key_rotation_cooldown | Epoch | 168 (≈ 7 d) | 1 | 8,760 | epochs | chain upgrade | immediate |
| P-STAKE-inactivity_epochs | Epoch | 2 | 1 | 24 | epochs | chain upgrade | next epoch end |
| P-STAKE-inactivity_scan | uint | 256 | 1 | 4,096 | ids per epoch | chain upgrade | next epoch end |

## 8. Invariants
| ID | Statement | Checked by |
|---|---|---|
| INV-STAKE-1 | balance(STAKING) == Σ_{v} v.bond (bonds of all validators not Withdrawn) | test (fuzz all ops) |
| INV-STAKE-2 | ∀ v with status ∈ {Pending, Active} or v.seated with status Active: v.bond == P-STAKE-bond | test |
| INV-STAKE-3 | consensus keys are unique across all validators ever registered; keyOwner entries are never deleted | test |
| INV-STAKE-4 | a Tombstoned validator never becomes Pending, Active or seated again | test, model |
| INV-STAKE-5 | Withdraw succeeds only if status == Unbonding and height ≥ unbondEndHeight | test |
| INV-STAKE-6 | activeCount == |{v : v.status == Active}| | test |
| INV-STAKE-7 | bond only ever increases via msg.value of the operator itself (Register, Unjail): no delegation | test |
| INV-STAKE-8 | an exiting validator's bond is slashable until Withdrawn (unbonding > evidence max age, INV-CONS-3) | test |

## 9. Lifecycles
```mermaid
stateDiagram-v2
  [*] --> Pending: Register
  Pending --> Active: OnEpochEnd (activationEpoch reached)
  Active --> Jailed: downtime / no-reveal / partial slash
  Jailed --> Active: Unjail (after jail_epochs, bond topped up)
  Pending --> Exiting: RequestExit
  Active --> Exiting: RequestExit
  Jailed --> Exiting: RequestExit
  Exiting --> Unbonding: OnEpochEnd (not seated)
  Unbonding --> Withdrawn: Withdraw (height ≥ unbondEndHeight)
  Active --> Tombstoned: double-sign / double-attest evidence
  Jailed --> Tombstoned: evidence
  Exiting --> Tombstoned: evidence
  Unbonding --> Tombstoned: evidence
  Tombstoned --> Unbonding: remaining bond > 0 (via exit queue)
```
`seated` is orthogonal: set/cleared only by COMM.OnEpochEnd. A Jailed/Exiting/Tombstoned validator can still be seated until COMM removes it.

## 10. Events and errors
| Event | Fields | When |
|---|---|---|
| Registered | id, operator, consPubKey, activationEpoch | Register |
| Ready | id, drawEpoch | MarkReady |
| DutyChanged | id, duty | Register, SetDuty |
| ExitRequested | id, epoch | RequestExit |
| Withdrawn | id, amount | Withdraw |
| KeyRotated | id, newKey | RotateKey |
| Jailed / Unjailed | id, untilEpoch | |
| Slashed | id, kind, amount, tombstone | Slash |

| Error | Raised by | Meaning |
|---|---|---|
| ErrWrongBond, ErrOperatorExists, ErrBadKey, ErrKeyUsed, ErrBadPoP | Register / RotateKey | see checks |
| ErrNotValidator | SetDuty, UnjailByDuty | |
| ErrBadDuty | Register, SetDuty | duty proof not signed by the duty key for this operator and chain; duty address zero, the operator, or already used |
| ErrCannotExit, ErrNotUnbonding, ErrStillUnbonding | exit flow | |
| ErrCannotRotate, ErrSeated, ErrCooldown | RotateKey | |
| ErrNotJailed, ErrStillJailed, ErrWrongTopUp | Unjail | |

## 11. Interactions
| Other component | Calls / is called | Data | Failure handling |
|---|---|---|---|
| BRIDGE | called: RecordSigners, ApplyEvidence | signer addresses, evidence | revert ⇒ bridge logs, block continues; signer counts for that block lost (downtime threshold tolerant) |
| COMM | called: OnEpochEnd_Stake; reads readyList, status | | part of epoch system call; revert ⇒ whole epoch transition rolled back, previous committee kept |
| FIN | calls Slash(DoubleAttest) | | |
| RAND | calls Slash(NoReveal) | | |
| TOKEN | reads signedCount for rewards; receives slashed funds | | |

## 12. Failure and adversarial cases
| Case | Actor | What they try | Response |
|---|---|---|---|
| Register someone else's consensus key | attacker | earn rewards for victim's node / grief | PoP signature required (C5) |
| Front-run key registration | attacker | block a victim's key | needs victim's PoP over attacker's address — impossible |
| Unbond before slash | validator | double-sign then exit | unbonding 21 d > evidence max age 14 d; Unbonding still slashable |
| Rotate key to dodge evidence | validator | | old key stays in consAddrOwner; evidence still maps |
| Readiness spam | anyone | bloat readyList | only Active validators, once per epoch; each costs a 100k bond to exist |
| Many validators per person | whale | more seats | allowed by design (ADR-0004); each needs a full bond; concentration tracked (K9) |
| Reentrancy on Withdraw | contract operator | re-enter | state zeroed before transfer (E1 before E2) |

## 13. Upgrade and migration notes
Changing P-STAKE-bond requires an upgrade migration that tops up or refunds every non-withdrawn validator in the same block. Validator struct additions must be append-only.

## 14. Acceptance criteria
| # | Given | When | Then |
|---|---|---|---|
| A1 | fresh operator, valid key+PoP | Register with exactly 100,000 | Pending; Active at next epoch end |
| A2 | each of C1–C5 violated | Register | corresponding error, no state change |
| A3 | Active, not seated | two accepted attestations in one epoch | listed once in readyList[e+1]; Pending or seated: not listed |
| A9 | duty address = operator / zero / already used | Register or SetDuty | ErrBadDuty |
| A10 | duty proof missing, for another operator, or by another key (front-running, binding a victim's address) | Register or SetDuty | ErrBadDuty (test/Attack.t.sol A2, A3) |
| A10 | Jailed for downtime with full bond, jail over | UnjailByDuty from the duty address | Active; from any other address → ErrNotValidator |
| A11 | Active, no attestation for 2 full epochs, a checkpoint finalized in that window | epoch end (or ReportInactive) | Jailed, kind Inactivity, bond intact; UnjailByDuty after jail period (localnet 2026-12-04) |
| A12 | same, but no checkpoint finalized in the window | epoch end / ReportInactive | not jailed / ErrNotInactive |
| A4 | Unbonding, height < end | Withdraw | ErrStillUnbonding |
| A5 | Unbonding | double-sign evidence for past height arrives | slashed 100%, Tombstoned, withdraw gets 0 |
| A6 | seated member signs 40% of epoch | epoch end | Jailed for 24 epochs, removed from committee |
| A7 | key rotated | evidence on old key | still slashes the validator |
| A8 | Jailed after 1% slash | Unjail with 1,000 coin top-up after jail period | Active, bond == 100,000 |

## 15. Open questions
- Q14 ed25519 verification precompile for PoP (EXEC).

## Changelog
- 0.1 — initial
- 0.6 — 2026-12-10 pre-launch review (docs/security/contracts-review.md): duty proof of possession (Register C6, SetDuty C2), dutyBoundAt; dutyOf(signer, h) counts only heights from binding to retirement.
- 0.5 — 2026-12-05 RecordSigners takes the absent list and returns seated members due for eviction (P-COMM-evict_after); Validator.lastSigned (slot 3, set on signing and on seating). Tests: Evict.t.sol, Scale.t.sol.
- 0.4 — 2026-12-04 Q18 inactivity rule: lastAttestEpoch per validator, bounded sweep S1b with finality guard, permissionless ReportInactive, Slash kind Inactivity (0%, jail only). Tests: contracts/test/Inactivity.t.sol.
- 0.3 — 2026-12-04 ADR-0013: duty address per validator (Register arg, SetDuty, dutyOwner, dutyRetiredAt); SignalReady removed, readiness via FIN → MarkReady; UnjailByDuty for slash-free jails.
- 0.2 — 2026-12-04 implementation: activations/exits FIFO ≤ 100 per epoch; readyMark → per-validator readyEpoch; signedCount → per-validator (epoch, count); downtime base = recorded blocks; sticky `tombstoned` flag (docs/contracts-report.md §deviations 5–7). Code: chain/contracts/src/SystemStaking.sol
