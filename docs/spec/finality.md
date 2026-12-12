# Checkpoint finality spec

- Spec ID: FIN
- Version: 0.7 — 2026-12-10
- Status: specified
- Mechanism skill: protocol-consensus
- Requirements covered: R-N7, R-N8
- Decisions: ADR-0006 (amended 2026-12-04), ADR-0013

## 1. Purpose and scope
Whole-pool finality: every `P-FIN-interval` blocks, every Active validator signs the checkpoint block hash; > 2/3 of the eligible snapshot makes it final. Provides the `finalized` RPC tag, double-attestation slashing, and the halt-recovery message format.
Not in scope: block production (CONS/COMM).

## 2. Actors and permissions
| Actor | Can do | Authorization |
|---|---|---|
| Active validator | sign attestation (EIP-712 signature by the node's duty key, sent as a zero-fee duty tx) | duty key (ADR-0013) |
| Anyone (relayer) | Attest (submit a signed attestation), ReportDoubleAttest | signature inside payload; msg.sender irrelevant |
| SYSTEM_CALLER | OpenCheckpoint (via BRIDGE onBlock) | system |

## 3. State
| Name | Type | Key | Written by | Notes |
|---|---|---|---|---|
| checkpoints | Map<Height, Checkpoint> | checkpoint height (multiple of interval) | OpenCheckpoint, Attest | pruned after 2 intervals except `lastFinal` |
| Checkpoint.hash | Hash | | OpenCheckpoint | block hash at that height |
| Checkpoint.eligible | uint32 | | OpenCheckpoint | snapshot of STAKE.activeCount at open |
| Checkpoint.attestCount | uint32 | | Attest | |
| Checkpoint.final | bool | | Attest | |
| attested | Map<(Height, ValidatorId), bool> | | Attest | |
| lastFinal | Height | | Attest | monotonic |

Attestation message (EIP-712, domain {name: "ChainCheckpoint", version: 1, chainId}):
`Attestation{uint64 height, bytes32 blockHash}` signed by the validator's duty key (secp256k1, `Validator.duty`). An accepted attestation also calls STAKE.MarkReady(id) (readiness for the next draw).

## 4. Operations
```
op Attest(caller, id: ValidatorId, height: Height, blockHash: Hash, sig: Sig<secp256k1>)
  auth:   signature by validators[id].duty (anyone may relay)
  checks:
    C1  checkpoints[height] exists and blockHeight ≤ height + P-FIN-interval        → ErrWindowClosed
    C2  ecrecover(EIP712(height, blockHash), sig) == validators[id].duty        → ErrBadSig
    C3  validators[id].status == Active and validators[id].activeSince ≤ height   → ErrNotEligible   # ⇒ attestCount ≤ eligible
    C4  attested[(height, id)] == false                                             → ErrAlreadyAttested
    C5  blockHash == checkpoints[height].hash                                       → ErrWrongHash   # other-fork attestations are evidence, not votes
  effects:
    E1  attested[(height, id)] := true ; cp.attestCount += 1
    E2  TOKEN.PayAttester(id, height)
    E3  if not cp.final and cp.attestCount * 3 > cp.eligible * 2:
          cp.final := true ; lastFinal := max(lastFinal, height)
  emits:  Attested{id, height} ; CheckpointFinalized{height, hash} when E3 fires
  cost:   O(1), 1 ecrecover, ≤ 4 storage writes

op ReportDoubleAttest(caller, id, height, hashA, sigA, hashB, sigB)
  auth:   anyone
  checks:
    C1  hashA ≠ hashB                                                               → ErrSameHash
    C0  height ≠ 0, height mod P-FIN-interval == 0, height < blockHeight (a checkpoint that exists)  → ErrNotCheckpoint
    C2  STAKE.dutyOf(ecrecover(EIP712(height, hashA), sigA), height) == id and same for B   → ErrBadSig
    C3  blockHeight ≤ height + P-CONS-evidence_max_age_blocks                       → ErrTooOld
  effects:
    E1  STAKE.Slash(id, P-FIN-slash_double_attest, DoubleAttest, tombstone = true)
  emits:  DoubleAttestSlashed{id, height}
```
Note: the duty key can be replaced (STAKE.SetDuty). Double-attest evidence is checked with STAKE.dutyOf(signer, height): a key answers for the heights from its binding to its retirement, so a retired key still answers for earlier heights and signatures made before binding never count.

## 5. Hooks
```
hook OpenCheckpoint(height)     # BRIDGE onBlock at height h+1 where h % P-FIN-interval == 0
  steps:
    S1  checkpoints[h] := {hash: parentHash, eligible: STAKE.activeCount, attestCount: 0, final: false}
    S2  delete checkpoints[h − 2 * P-FIN-interval] unless it equals lastFinal
```
The node's duty runner signs `Attest` for each open checkpoint and submits it as a zero-fee duty tx (ADR-0013).

### Halt recovery (off-chain, ADR-0006 amended)
If no block is committed for `P-FIN-halt_timeout` (wall-clock, operator procedure, not consensus). Tool: `nirad recovery` (`x/sysvalset/recovery*.go`), contract side `COMMITTEE.recover`.
1. Operators stop their nodes and `nirad export` the state at the last committed height H. `nirad recovery prepare --halt-height H` adds the record `sysvalset.recovery{halt_height: H, halt_time, halt_block_hash, signatures: []}` (time and CometBFT hash of block H, read from the node's own block store: every honest node holds the same block), sets `initial_height = H+2`, sets `genesis_time = halt_time + 1 s` and empties the CometBFT genesis validators. `genesis_time` is outside the signed app_state, so InitChain refuses to start unless it equals the signed `halt_time + 1 s`: the first block of the recovered chain is never older than the halt (a kept original `genesis_time` would move `block.timestamp` back to the chain's launch), and no coordinator can choose it. H+1 is skipped: it was never committed but validators may have voted on it in the halted rounds, and their CometBFT sign state is reset by the restart.
2. Each operator compares `nirad recovery hash` with their own `prepare` output and signs with the duty key (`nirad recovery sign`): `digest = keccak256("nira-recovery-v1" ‖ chainId(32) ‖ H(8) ‖ stateHash)`, `stateHash = sha256(canonical JSON of app_state with the signature list emptied)`. A signature over a different state recovers to an unknown address and does not count.
3. Signatures are added to the file (`nirad recovery add-signatures`). At InitChain every node recovers the signers, keeps distinct Active validators, and requires `3·signers > 2·activeCount` **and** more than 1/3 of the committee at H among them (`RecoveryQuorum`); otherwise the node refuses to start. The second condition makes the restart safe: the halted chain needs more than 2/3 of that committee for its next block, and signers have locked their consensus key (automatic) or stopped their node (manual), so it cannot continue unless validators sign both, which needs the BFT assumption to fail.
4. `COMMITTEE.recover(H)` seats a committee drawn from the **whole Active pool** (COMM spec, Recover): partial Fisher–Yates over the Active ids with `seed = keccak256(mix[currentEpoch] ‖ "RECOVERY" ‖ chainId ‖ H)`, `min(active, P-COMM-size)` seats. The signatures authorize the restart but do not shape the new state, so any valid signature set gives the same chain. Old members not drawn are unseated with **no jail and no slash** (non-signing during a halt is not provable); if they stay offline the inactivity rule (STAKE) jails them later. No team key is involved.

Automatic recovery (`x/sysvalset/recovery_auto.go`, `app/recovery_app.go`; app.toml `[nira] recovery-auto`, default on, `recovery-halt-timeout`, default 30 min = P-FIN-halt_timeout). The node runs steps 1–3 itself:
- no block for the timeout ⇒ it records `recovery/state.json {export, H}` and stops; its supervisor restarts it;
- before CometBFT loads: `nirad export`, `prepare`, the recovery vote signed by the duty key (the signer builds the digest itself, local or remote), then the **lock**: `priv_validator_state.json` is set to the highest height, so CometBFT's own double-sign protection refuses every vote and proposal on the halted chain (the real state is kept and restored later). A node whose last signature is a precommit for a block above H does not vote (that block may be committed somewhere) and leaves the decision to operators;
- it runs on the halted chain only to gossip votes (`duty.RecoveryMagic`, mempool, never in a block: PrepareProposal drops them, ProcessProposal rejects a block with one; re-gossiped every 10 s) and counts those for its own (H, state hash) from Active duty keys;
- at `RecoveryQuorum` it writes the signatures into the genesis, gossips all votes once more, restarts, moves `data` to `data.halt-H`, installs the genesis (old one kept), restores the real sign state and starts at H+2; it relays the quorum votes for 43,200 blocks so validators that were offline reach the quorum themselves and follow;
- late join: a node that is not voting and receives relayed votes for its own last committed height H, from distinct Active duty keys at H, that reach `RecoveryQuorum` for one state hash starts its recovery at once (no halt timeout) and counts those votes after its export restart. A quorum is the authority the restart needs anyway, so a minority cannot trigger it; until the node joins, recovered peers drop it for consensus messages below their initial height and CometBFT redials persistent peers at once (≈ 500 reconnects/s measured), so the wait is kept short. Signers checked per height are capped at 1,000;
- a block above H on the halted chain at any point ⇒ the node unlocks, drops its recovery files and restarts normally (`nirad recovery unlock` does the same by hand).
Verified on the localnet (2026-12-05): 11 validators, 4 stopped ⇒ halt; 7 votes (not a quorum) ⇒ locked, waiting; a returning node made 8 ⇒ every node restarted into the same chain at H+2, supply exact; the 3 nodes that were down for the whole vote joined later from relayed votes with the same app hash. An isolated node locked at its own H and unlocked when the network reappeared.

Block H+1 does not exist. JSON-RPC (`nirasys`) serves it as an empty gap block whose parent is `halt_block_hash`, and reports the gap block as the parent of H+2 (CometBFT starts H+2 with an empty parent), so explorers and clients see contiguous numbers and an unbroken hash chain. `eth_getBalance` at H+1 reads the recovery genesis; other state calls at H+1 fail (docs-site `api/nira-rpc.md`).

Restart from export without a recovery record keeps the exported validator set (no `initGenesis`): used for planned restarts and halt-height upgrades.

## 6. Queries
| Query | Inputs | Returns | Bound |
|---|---|---|---|
| lastFinalized | — | (height, hash) | O(1) — backs RPC `finalized` tag (EXEC) |
| checkpoint | height | Checkpoint | O(1) |
| hasAttested | height, id | bool | O(1) |

## 7. Parameters
| ID | Type | Default | Min | Max | Unit | Changed by | Runtime-change effect |
|---|---|---|---|---|---|---|---|
| P-FIN-interval | uint32 | 300 (≈ 10 min) | 100 | 1,800 | blocks | chain upgrade | must divide P-COMM-epoch_length |
| P-FIN-slash_double_attest | Ratio | 100% | 50% | 100% | of bond | chain upgrade | new reports only |
| P-FIN-halt_timeout | Duration | 30 min | 10 min | 24 h | wall-clock, per node (app.toml `recovery-halt-timeout`) | operator | next halt |

Finality threshold is fixed at strictly > 2/3 (not a parameter).

## 8. Invariants
| ID | Statement | Checked by |
|---|---|---|
| INV-FIN-1 | at most one counted attestation per (checkpoint, validator) | test |
| INV-FIN-2 | cp.final ⇔ cp.attestCount × 3 > cp.eligible × 2 | test |
| INV-FIN-3 | lastFinal never decreases; checkpoints[lastFinal].hash equals the canonical block hash at that height | test, model |
| INV-FIN-4 | two conflicting checkpoints at the same height can both be final only if > 1/3 of eligible validators signed both (all slashable) | model |
| INV-FIN-5 | finality is off the block-production path: missing attestations never stop block production | test (chaos) |

## 9. Lifecycles
```mermaid
stateDiagram-v2
  [*] --> Open: OpenCheckpoint
  Open --> Final: attestCount > 2/3 eligible
  Open --> Expired: window closed without 2/3
  Final --> [*]
  Expired --> [*]
```
An expired checkpoint is not fatal; the next one can finalise (finality covers all earlier blocks).

## 10. Events and errors
| Event | Fields |
|---|---|
| Attested | id, height |
| CheckpointFinalized | height, hash |
| DoubleAttestSlashed | id, height |

| Error | Meaning |
|---|---|
| ErrWindowClosed, ErrBadSig, ErrNotEligible, ErrAlreadyAttested, ErrWrongHash, ErrSameHash, ErrTooOld | see checks |

## 11. Interactions
| Other component | Calls / is called | Failure handling |
|---|---|---|
| BRIDGE | OpenCheckpoint in onBlock | revert ⇒ checkpoint skipped; next one opens normally |
| STAKE | reads status/activeCount; Slash | — |
| TOKEN | PayAttester | budget exhausted ⇒ attestation still counts, pays 0 |
| EXEC (RPC) | reads lastFinalized | — |

## 12. Failure and adversarial cases
| Case | Actor | What they try | Response |
|---|---|---|---|
| Committee forks the chain (≥ 1/3 seats) | captured committee | two committee-final branches | honest pool attests one; other branch cannot reach 2/3 unless > 1/3 pool double-attests (slashable) |
| Censor attestations | captured proposers | stall finality | proposer rotates each block; any relayer can submit; finality stall visible, blocks continue |
| Replay attestation on another chain | relayer | | chainId in EIP-712 domain |
| Attest for unseen hash | validator | | ErrWrongHash; signed message usable as evidence if it conflicts |
| Lazy copying | validator | sign without running a node | signs a hash it can only get from a synced node; copying an RPC is possible — reward only, no safety impact if RPC honest (accepted) |

## 13. Upgrade and migration notes
Signature aggregation (BLS) can replace per-validator Attest later without changing the threshold or the EIP-712 message.

## 14. Acceptance criteria
| # | Given | When | Then |
|---|---|---|---|
| A1 | 300 eligible | 201st valid attestation | final, lastFinal updated |
| A2 | 300 eligible | 200 attestations | not final |
| A3 | attestation signed by wrong key | Attest | ErrBadSig |
| A4 | two signed attestations, different hashes, same height | ReportDoubleAttest | tombstoned, bond to reserve |
| A5 | attestations stop entirely | 10 intervals | blocks keep coming, lastFinal unchanged |
| A6 | halt simulated (3 of 7 seated stopped) | recovery genesis with > 2/3 of Active signatures | network resumes at H+2, committee = signers, no slash; ≤ 2/3 or tampered state ⇒ node refuses to start (localnet 2026-12-04) |

## 15. Open questions
- Q15 Operator-key rotation for attestation/withdraw keys (blocking: no).

## Changelog
- 0.1 — initial
- 0.2 — 2026-12-04 implementation: checkpoint stores its attester budget; attestations tracked in per-checkpoint bitmaps; malformed signatures revert ErrBadSig (deviation 9). Code: SystemFinality.sol
- 0.7 — 2026-12-10 pre-launch review: ReportDoubleAttest C0 (past checkpoint heights only); dutyOf ignores heights before the key was bound.
- 0.6 — 2026-12-05 recovery record holds the halt block time and hash; genesis_time = halt time + 1 s, checked at InitChain; JSON-RPC gap block at H+1. Found with an explorer attached: the first recovered block carried the chain's launch time, and its zero parentHash plus the missing H+1 made Blockscout reject H+2 and retry H+1 in a loop. Late join without the halt timeout (relayed quorum), vote re-gossip 10 s: a late node joined in 19 s instead of after its 30 min timeout.
- 0.5 — 2026-12-05 automatic halt recovery (node-side, consensus-key lock), quorum also needs more than 1/3 of the committee at H, recovered committee drawn from the whole Active pool (any valid signature set gives the same chain).
- 0.4 — 2026-12-04 halt recovery built: committee drawn from the signers, initial height H+2, keccak digest over the state hash, no jail for unseated members; restart from export keeps the set. Duty signer guard refuses a second hash per checkpoint height.
- 0.3 — 2026-12-04 ADR-0013: attestations signed by the duty key, delivered as zero-fee duty txs; accepted attestation ⇒ STAKE.MarkReady; double-attest attribution via dutyOf(signer, height).
