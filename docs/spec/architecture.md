# Architecture — <Chain name TBD>

- Version: 0.1 (2026-12-04)
- Status: accepted (ADR-0001…0008). Component detail in docs/spec/*.md

## 1. Overview
Sovereign proof-of-stake L1 (ADR-0001). Users see a plain EVM chain: MetaMask, Solidity, Ethereum JSON-RPC. Underneath, a BFT consensus engine finalises every block.

The validator state machine (registration, bonding, exit, committee selection, slashing bookkeeping, rewards) lives in **system contracts** at fixed addresses in the EVM state. A thin native **consensus bridge** is the only non-EVM logic: it feeds consensus facts (signers, evidence, epoch boundary) into the contracts via system calls and passes the committee the contracts pick back to the consensus engine (ADR-0002).

Anyone bonding exactly `P-STAKE-bond` joins an unbounded **validator pool**. Each epoch a random **committee** of `P-COMM-size` (100) validators runs consensus, rotating a quarter of its seats per epoch (ADR-0003). The committee gives fast finality (2 s); the **whole pool** attests a checkpoint every 300 blocks for full finality (≈ 10 min), so full security rests on all bonds, not on the sample (ADR-0006). Equal voting power, no delegation (ADR-0004). No admin key (ADR-0005).

## 2. Actors and node roles
| Role | Does | Count (now → target) | Permission | Hardware / connectivity | Stakes / bonds | Rewarded for | Penalised for |
|---|---|---|---|---|---|---|---|
| Committee validator | Proposes and signs blocks for its epoch(s) | 100 (P-COMM-size) | Random selection from pool | 8c / 32 GB / 1 TB NVMe / 100 Mbps | `P-STAKE-bond` | Signed blocks (equal share of epoch rewards) | Double-sign: slash + permanent ban. Missed blocks > threshold: jail |
| Pool validator | Keeps a synced node, attests checkpoints, waits to be drawn, submits readiness + randomness reveals | 0 → unbounded (design for 10k) | Permissionless (bond) | Same as committee (must be ready when drawn) | `P-STAKE-bond` | Checkpoint attestations (30% of release) + committee duty when drawn (70%) | Conflicting attestations: slash 100% + ban. Not ready: simply not drawn. Missed reveal: 1% slash + jail |
| Full / RPC node | Serves JSON-RPC, verifies chain | any | Permissionless | 4c / 16 GB / NVMe | none | none (service business) | none |
| User | Sends EVM txs, deploys contracts | any | Permissionless | wallet | gas fees | — | — |

## 3. Trust assumptions
| ID | Assumption | Needed for | If violated |
|---|---|---|---|
| T1 | < 1/3 of all pool bonds is Byzantine | Safety of full finality | Conflicting checkpoints need > 1/3 of all bonds to double-attest, all slashable |
| T2 | > 2/3 of the current committee is online and honest | Liveness | Chain halts; pool-signed recovery committee (> 2/3 pool bonds) restarts it; non-signers slashed (ADR-0006) |
| T3 | < 1/3 of the current committee is Byzantine | Fast finality (2 s) | Fast-finalised block can be reverted; double-signers slashed; full finality never confirms the bad fork |
| T4 | Randomness seed cannot be biased beyond withholding 1 reveal per controlled committee member, and withholding is penalised | Fair, unpredictable selection | Attacker steers seats toward own validators (K4) |
| T5 | Consensus bridge and staking contracts are bug-free; no admin key | Integrity of validator set | Invalid set ⇒ halt (K3); fix only via coordinated upgrade (K6) |
| T6 | New nodes sync from a checkpoint within the unbonding period | Long-range attack resistance | Old exited keys could feed a fake history (K7) |

## 4. Components
| Component | Responsibility | Owner skill | Depends on |
|---|---|---|---|
| Consensus | BFT, single-block finality, accepts validator updates at block end | protocol-consensus | Consensus bridge |
| Validator registry & bonding (contract) | Register (bond + consensus pubkey + proof of possession), exit, unbond, withdraw; pool membership | protocol-staking-validators | EVM |
| Committee selection (contract) | Each epoch: replace `P-COMM-rotation` seats by uniform random draw from ready, eligible pool; emit committee | protocol-staking-validators | Registry, Randomness |
| Randomness beacon (contract) | Commit-reveal seed from committee members; penalise missing reveals | protocol-randomness | Committee |
| Slashing & liveness (contract) | Record signed/missed blocks, apply evidence, jail/slash/ban | protocol-staking-validators | Consensus bridge |
| Checkpoint finality (contract + RPC + node recovery tool) | Collect pool attestations every `P-FIN-interval` blocks; mark checkpoint final at > 2/3 pool bonds; slash conflicting attestations; RPC `finalized` tag; pool-signed halt recovery | protocol-consensus | Registry, EVM |
| Rewards & reserve (contract) | Fixed supply, no mint/burn. Reserve releases ≈ 10%/yr of free balance; fees and slashes refill it; pull-based claims (ADR-0007) | protocol-tokenomics | Committee, Finality |
| Consensus bridge (native) | Block start: pass signers + evidence into contracts. Block end on epoch boundary: read committee, validate, return updates. Bounded gas, never reverts consensus | protocol-state-execution | EVM, Consensus |
| EVM execution & JSON-RPC | Ethereum-equivalent execution, native coin as EVM balance, JSON-RPC | protocol-state-execution | — |

```mermaid
flowchart LR
  User -- EVM tx --> RPC[JSON-RPC] --> Mempool --> Consensus
  Consensus -- block start: signers, evidence --> Bridge
  Bridge -- system call --> Contracts[Staking / Committee / Randomness / Slashing / Rewards contracts]
  Contracts -- epoch end: committee --> Bridge
  Bridge -- validated updates --> Consensus
  Consensus --> EVM[EVM execution] --> State
```

## 5. Lifecycles
### Transaction
Wallet → JSON-RPC (≈50 ms) → mempool gossip (≈200 ms) → inclusion by proposer (≤ 2 s) → EVM execution → finality at commit of same block (1 block). Observable via RPC after commit. Budget: ≤ 3 s p95 submit-to-final.

### Block
1. Block start: bridge system-calls `recordBlock(signers[], proposer)` and `submitEvidence(...)` with fixed gas cap.
2. User txs execute in the EVM.
3. Block end: rewards accrue lazily; if height is an epoch boundary, epoch transition runs.

### Checkpoint (every `P-FIN-interval` = 300 blocks)
1. Each Active validator's node signs an EIP-712 attestation (height, blockHash) with its duty key and gossips it as a zero-fee duty tx; the proposer includes it and BeginBlock runs it (ADR-0013). Anyone may still relay a signed attestation as a normal tx.
2. Contract counts bonds per hash; at > 2/3 of pool bonds the checkpoint is final; RPC `finalized` moves forward.

### Epoch (every `P-EPOCH-length` = 1,800 blocks)
1. Activate: validators registered last epoch become eligible; exits requested last epoch leave the pool and start unbonding.
2. Seed: finalise randomness from reveals of epoch e−1 (commitments made in e−2) → seed for epoch e+1 (one-epoch lookahead).
3. Rotate: remove the `P-COMM-rotation` (25) longest-serving members, plus jailed/exited members; draw replacements uniformly without replacement from pool members who submitted a readiness tx for this epoch.
4. Validate: bridge checks result — non-empty, unique 32-byte ed25519 keys, size ≤ `P-COMM-size`, change ≤ 1/3 of power. On any failure: keep the previous committee and emit an alert event (INV, K3).
5. Apply: consensus engine starts using the new committee (CometBFT applies updates at H+2).
6. Rewards: epoch reward pot split equally among members by blocks signed.

If pool ≤ `P-COMM-size`, the whole eligible pool is the committee (standard BFT).

## 6. Failure scenarios
| Scenario | Expected behaviour | Recovery |
|---|---|---|
| > 1/3 committee offline | Chain halts, safety kept | Members come back online; if not, pool-signed recovery committee (ADR-0006) |
| > 1/3 of pool fails to attest | Full finality pauses; fast finality and blocks continue | Members come back; missed attestations earn no reward |
| Network partition | Side with > 2/3 continues; other halts. No fork | Heal partition |
| Pool validators drawn but offline | They fail the readiness check and are never seated; replaced by next draws | Automatic |
| Attacker wins ≥ 1/3 seats | Can delay blocks or double-sign a fast-final block; full finality unaffected | Slash via evidence; pool-signed recovery if halted (ADR-0006) |
| Bridge/contract returns invalid set | Bridge rejects, keeps previous committee, chain continues | Fix via chain upgrade |
| System call runs out of gas | Call reverts inside bridge; consensus continues with previous state | Fix via chain upgrade; gas bounds tested (K5) |
| Key compromise of privileged role | No privileged role exists (ADR-0005). Validator key compromise = that validator slashed | Operator rotates keys (Q: key rotation in spec) |

## 7. Cross-cutting
- Determinism: contracts use only on-chain data; no timestamps for selection; seed from commit-reveal only.
- Upgrade path: system contract code/params change only via chain upgrade at a fixed height (ADR-0005).
- Governance: none at launch.
- Privacy: none.
- Observability: contracts emit events for registration, selection, jail, slash, set rejection.

## 8. Open points
CHAIN.md Q2–Q10, K1–K7.
