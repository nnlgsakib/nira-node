# Nira Chain

> Simple proof-of-stake EVM chain on Cosmos SDK: validator logic lives in EVM contracts, anyone bonding a fixed amount joins the validator pool, a random committee runs BFT consensus each epoch.

## Status
- Mode: production
- Phase: build
- Last updated: 2026-12-05 (halt tolerance: mid-epoch eviction, automatic halt recovery)
- Next step: external audit (contracts + x/sysvalset + duty), multi-host testnet `nira_9988992-1` on Linux (`ops-infrastructure`), genesis ceremony (`ops-launch`). Code-side gaps closed 2026-12-04: inactivity rule, halt recovery, height-scheduled forks, duty signer guard + remote signer, per-signer duty limits, 1 gwei fee floor, load test (localnet: 500 tx/s offered, all included, p99 3.6 s)

## Idea
Full text: docs/idea.md.
- EVM chain built on Cosmos SDK; EVM (MetaMask, Solidity, JSON-RPC) is the main interface.
- Staking and validator-set logic implemented as smart contracts, not native modules.
- Anyone locking a fixed amount of the native coin becomes a validator from the next epoch. No delegation. Equal voting power.
- Unlimited validator pool; a slot mechanism picks a bounded committee per epoch so BFT cost stays fixed.
- No admin key: contract changes only through coordinated chain upgrades.

## Requirements
### Functional
- R-F1 Any account registers as validator by locking exactly `P-STAKE-bond` native coin plus a consensus public key in the staking contract.
- R-F2 A registered validator becomes eligible for committee selection from the next epoch boundary.
- R-F3 No delegation: only the bonding account's own coin counts.
- R-F4 Each epoch a committee of `P-COMM-size` validators is drawn at random from the eligible pool; only the committee signs blocks.
- R-F5 Validator may exit: leaves pool at next epoch boundary, bond withdrawable after `P-STAKE-unbonding_blocks` (21 d).
- R-F6 Double-signing is slashed and the validator removed permanently; downtime while in committee leads to jailing.
- R-F7 Rewards come only from the reserve contract (30% of supply, refilled by fees and slashes): 70% to committee by blocks signed, 30% to checkpoint attesters (ADR-0007).
- R-F9 Fixed total supply 510,000,000 coin; no inflation, no burn. Genesis: 153 M reserve, 357 M admin wallet (user).
- R-F8 Anyone can deploy EVM contracts; standard Ethereum wallets and tooling work unchanged (assumed).
### Non-functional
- R-N1 Block time ≤ 2 s p95; finality 1 block (deterministic BFT) (proposed).
- R-N2 Committee size 100; pool unbounded by protocol (≤ 3,570 by supply), epoch transition gas-bounded (≤ 30 M system gas).
- R-N3 Epoch = 1,800 blocks ≈ 1 h (proposed).
- R-N4 Validator node: 8 cores, 32 GB RAM, 1 TB NVMe, 100 Mbps symmetric (proposed).
- R-N5 ≥ 200 native transfers/s and ≥ 50 ERC-20 transfers/s sustained (proposed, benchmark in quality-testing).
- R-N6 New full node synced < 1 h via state sync (proposed).
- R-N7 Full (pool) finality: violating it requires > 1/3 of all pool bonds to sign conflicting checkpoints, all slashable (ADR-0006).
- R-N8 Full finality ≤ 10 min p95 (`P-FIN-interval` = 300 blocks) (proposed).
### Constraints
- R-C1 Cosmos SDK + CometBFT (user).
- R-C2 EVM is the primary user interface, Ethereum-tooling compatible (user).
- R-C3 Staking/validator state machine in smart contracts (user).
- R-C4 No admin key; staking contract/params change only via coordinated chain upgrade (user, ADR-0005).
- R-C5 Production mode: phase gates enforced (user).
### Non-goals
- Delegation, liquid staking, stake-weighted voting power.
- On-chain governance at launch (later, ADR-0005 revisit).
- Bridges / IBC at launch (assumed, Q4).

## Architecture
Detail: docs/spec/architecture.md
- Architecture class: sovereign PoS L1 (ADR-0001)
- Node roles: committee validator, pool validator (bonded, waiting), full/RPC node
- Finality: fast (2 s, committee BFT) + full (≈ 10 min, > 2/3 of whole pool attests checkpoints) (ADR-0006)
- Trust assumptions: < 1/3 of all pool bonds Byzantine for full finality (T1); > 2/3 of committee online for liveness, with pool-signed recovery if not (T2); < 1/3 of committee Byzantine for fast finality (T3); randomness seed unbiasable beyond 1 bit per withheld reveal (T4)

## Stack
- Framework + versions: cosmos/evm v0.7.5 (`evmd` base), cosmos-sdk v0.54.5, cometbft v0.39.4, go 1.26.x, cosmos/go-ethereum v1.17.2-cosmos-0 (verified 2026-12-12; v0.7.5 is the newest cosmos/evm, SDK v0.55 not supported by it yet)
- Adapter skill: stack-cosmos-evm (verified on v0.6.0/Ignite — v0.7.4 wiring gap, Q16)
- Decision: [ADR-0009](docs/decisions/0009-stack-cosmos-evm.md), [ADR-0010](docs/decisions/0010-sysvalset-module-replaces-staking.md)
- Modules: auth, bank, consensus, upgrade, vm, feemarket, **sysvalset** (new). Removed: staking, distribution, slashing, mint, gov, evidence, erc20, IBC

| Component | Surface | Location | ADR |
|---|---|---|---|
| CONS | client (engine config) | CometBFT v0.39.4, genesis consensus params | ADR-0009 |
| BRIDGE | native module | `x/sysvalset` (Begin/EndBlock system calls, validator updates, fee sweep, ante allowlist) | ADR-0010 |
| STAKE | system contract | `SystemStaking.sol` (genesis predeploy) | ADR-0002 |
| COMM | system contract | `SystemCommittee.sol` | ADR-0002 |
| RAND | system contract | `SystemRandom.sol` | ADR-0008 |
| FIN | system contract + RPC + off-chain service + client | `SystemFinality.sol`; `nira_lastFinalized` JSON-RPC + `/nira/v1/consensus`; node duty runner attests (zero-fee duty txs); `recover` CLI todo | ADR-0006, ADR-0013 |
| TOKEN | system contract + native hook | `SystemReserve.sol`; fee sweep in x/sysvalset | ADR-0007 |
| EXEC | native | x/vm + x/feemarket (no burn), ed25519-verify precompile `precompiles/ed25519` @0x…0E25 | ADR-0009 |
| Explorer API | native (in-process) | `explorer`: REST `/nira/v1/*` (:1317), JSON-RPC `nira_*` (:8545) | ADR-0011 |
| Validator duties | client (in node) + system tx | `duty`: duty key, duty pool, runner inside `nirad start` (attest ⇒ ready, commit-reveal, unjail after slash-free jail); `nirad duty register-tx` for the operator wallet | ADR-0013 |
| Admin allocation | genesis balance | one admin EOA (no protocol role) | ADR-0012 |

## Components
| Component | protocol-* skill | Spec | Status | Evidence |
|---|---|---|---|---|
| Staking registry, jail, slash (STAKE) | protocol-staking-validators | [staking.md](docs/spec/staking.md) v0.5 | built | `SystemStaking.sol` @0x…1000; tests [report](docs/contracts-report.md); `register` with ed25519 PoP works on chain |
| Committee selection (COMM) | protocol-staking-validators | [committee.md](docs/spec/committee.md) v0.4 | built | `SystemCommittee.sol` @0x…1001; epoch gas 11.7 M worst case; mid-epoch eviction (150 missed blocks, 1:1 replacement, evict 4.8 M worst case) |
| Randomness (RAND) | protocol-randomness | [randomness.md](docs/spec/randomness.md) v0.2 | built | `SystemRandom.sol` @0x…1002; commit-reveal by in-node duties on localnet |
| Checkpoint finality & halt recovery (FIN) | protocol-consensus | [finality.md](docs/spec/finality.md) v0.6 | built | automatic recovery (consensus-key lock, vote gossip, quorum > 2/3 pool and > 1/3 halted committee) verified on localnet 2026-12-05; `SystemFinality.sol` @0x…1003; in-node duties attest (zero fee); `nirad recovery` + `COMMITTEE.recover` — localnet halt (3/7 seated down) recovered at H+2 with 7/9 signatures; ≤ 2/3 or tampered state refused |
| Reserve & rewards (TOKEN) | protocol-tokenomics | [tokenomics.md](docs/spec/tokenomics.md) v0.2 | built | `SystemReserve.sol` @0x…1004; supply 510 M held on devnet |
| Consensus bridge (BRIDGE) | protocol-state-execution | [bridge.md](docs/spec/bridge.md) v0.2 | built | `x/sysvalset`: genesis via initGenesis, signers, evidence (chunked), checkpoints, epoch updates, V1–V4, fee sweep |
| Consensus config (CONS) | protocol-consensus | [consensus.md](docs/spec/consensus.md) | built | 10-node Docker localnet: rotation, jail/unjail, finality ([record](docs/deployments/localnet.md)) |
| Explorer API + monitoring | — | [api.md](docs/api.md) | built | `/nira/v1/*`, `nira_*`, `nira` logs, Prometheus `nira_*`; 1,850 req/s on localnet |
| Validator duties (in node) | protocol-consensus | [ADR-0013](docs/decisions/0013-in-node-zero-fee-duties.md) | built | `duty` + `x/sysvalset` BeginBlock: zero-fee duty txs for attest/commit/reveal/unjailByDuty; replaces `nirad agent` |
| EVM execution & RPC (EXEC) | protocol-state-execution | [execution.md](docs/spec/execution.md) | built | `app/app.go`, eth-only ante, ed25519 precompile (Q14), explorer API; eth `finalized` = CometBFT commit, pool finality via `nira_lastFinalized` |

Registries: [parameters](docs/spec/parameters.md) (37) · [invariants](docs/spec/invariants.md) (43) · [glossary](docs/spec/glossary.md)

## Decisions
| ADR | Title | Status |
|---|---|---|
| [ADR-0001](docs/decisions/0001-architecture-class.md) | Sovereign PoS L1 | accepted |
| [ADR-0002](docs/decisions/0002-staking-in-evm-contracts.md) | Staking logic in EVM system contracts + thin consensus bridge | accepted |
| [ADR-0003](docs/decisions/0003-committee-slot-selection.md) | Unlimited pool, random committee with partial rotation | accepted |
| [ADR-0004](docs/decisions/0004-fixed-bond-equal-power.md) | Fixed bond, equal voting power | accepted |
| [ADR-0005](docs/decisions/0005-no-admin-key.md) | No admin key; changes via chain upgrade | accepted |
| [ADR-0006](docs/decisions/0006-pool-checkpoint-finality.md) | Whole-pool checkpoint finality + pool-signed halt recovery (amended) | accepted |
| [ADR-0007](docs/decisions/0007-fixed-supply-reserve-rewards.md) | Fixed supply, reserve-funded rewards, fees recycled | accepted |
| [ADR-0008](docs/decisions/0008-commit-reveal-randomness.md) | Commit-reveal XOR randomness | accepted |
| [ADR-0009](docs/decisions/0009-stack-cosmos-evm.md) | Stack: cosmos/evm v0.7.4 from evmd | accepted (spike passed, [report](docs/spike-0009.md)) |
| [ADR-0010](docs/decisions/0010-sysvalset-module-replaces-staking.md) | x/sysvalset replaces x/staking; reduced module set | accepted (spike confirmed) |
| [ADR-0011](docs/decisions/0011-network-identity.md) | Nira Chain identity, chain ids 9988990/1/2 | accepted |
| [ADR-0012](docs/decisions/0012-single-admin-address.md) | Admin allocation in one admin address | accepted (user) |
| [ADR-0013](docs/decisions/0013-in-node-zero-fee-duties.md) | Validator duties inside the node as zero-fee system txs (BSC/Ronin/Celo pattern); duty key; readiness from attestations | accepted (user) |

## Open questions
- [x] Q1 Nira Chain, NIRA/`anira`, chain ids mainnet 9988990, devnet 9988991, testnet 9988992 (ADR-0011)
- [x] Q2 Bond 100,000; supply 510 M (user, ADR-0007)
- [x] Q3 Rewards from reserve, no inflation/burn (user + ADR-0007)
- [ ] Q4 Bridges/IBC at launch? (blocking: no, assumed no)
- [x] Q5 Slashes: double-sign 100% + tombstone, downtime jail 0%, no-reveal 1% (staking.md, randomness.md)
- [x] Q6 Unbonding 21 d (staking.md)
- [x] Q7 Commit-reveal (ADR-0008)
- [x] Q8 Only MsgEthereumTx accepted from users (ADR-0010)
- [ ] Q9 Genesis validator set (from admin allocation) (blocking: no, ops-launch)
- [ ] Q10 Team: Go + Solidity (assumed); timeline, audit budget still open (blocking: no)
- [x] Q11 Admin allocation in one admin address, distributed later by the admin (user, ADR-0012)
- [x] Q12 EVM fork: Osaka since cosmos/evm v0.7.5 (its default chain config, security release); system contracts compiled for prague run unchanged (no MODEXP/P256 use). Testnet switched at halt height 59973. Fork schedule pinned in `config/evm.go` (library defaults cannot change EVM rules; `TestEVMChainConfigPinned`). Binary switches: on-chain plan via `SchedulePlan` fork + `Upgrades` handlers, Cosmovisor-compatible (docs/operations/upgrades.md)
- [x] Q13 Min base fee 1 gwei: feemarket `min_gas_price` in genesis defaults (`app/genesis.go`)
- [x] Q14 ed25519-verify precompile @0x…0E25 built (`precompiles/ed25519`, active via genesis `active_static_precompiles`)
- [x] Q15 Operator-key rotation: not needed on the server; the node uses a separate duty key, replaceable with `setDuty` (ADR-0013)
- [x] Q17 Remote signer for the duty key: `nirad duty signer` over SecretConnection, IDs pinned both ways, guard on the signer (`duty/remote.go`); local key guarded by `data/duty_sign_state.json`. HSM/KMS backend still open
- [x] Q18 Inactivity rule: no attestation for 2 full epochs while a checkpoint finalized ⇒ jail, 0% (STAKE S1b, `reportInactive`); verified on localnet
- [ ] Q16 stack-cosmos-evm adapter verified on v0.6.0; refresh for v0.7.4 via build-stack-adapter (blocking: no)
- [x] Q19 Upgrade trigger without x/gov: forks compiled into the binary, scheduled by height (`app/upgrades.go`, `SetSystemCode` for contract fixes); runbook in docs-site validators/upgrades

## Risks
| ID | Risk | Likelihood | Impact | Mitigation | Owner skill |
|---|---|---|---|---|---|
| K1 | Attacker wins ≥ 1/3 of a committee by luck and breaks fast finality | low | medium | Full finality from whole pool (ADR-0006); double-sign slashing; bridges/exchanges use `finalized` | protocol-consensus |
| K2 | Committee stalls (> 1/3 offline/refusing) ⇒ chain halts | low | high | Partial rotation, readiness check, mid-epoch eviction of silent members, automatic pool-signed recovery after 30 min (FIN §5) | ops-launch |
| K3 | Invalid/duplicate key or empty set reaches consensus ⇒ halt | low | critical | BRIDGE V1–V4 validation, keep previous set; PoP + uniqueness in STAKE | protocol-state-execution |
| K4 | Seed manipulation biases committee selection | medium | medium | Commit-reveal, 1% slash + jail per withheld reveal, list locked one epoch ahead; full finality pool-wide | protocol-randomness |
| K5 | System-call gas blowup | low | high | All loops bounded by params; 30 M epoch gas; fuzz | quality-testing |
| K6 | No admin key ⇒ bug fix needs coordinated upgrade | medium | high | Audits, formal checks; height-scheduled forks with `SetSystemCode` (`app/upgrades.go`) + runbook | ops-upgrades |
| K7 | Long-range attack using exited keys | low | high | Unbonding 21 d > evidence age 14 d; state sync from finalized checkpoint | protocol-staking-validators |
| K8 | Attestation txs consume block space | low | low | ≤ 3,570 validators by supply ⇒ ≤ 12 tx/block | protocol-state-execution |
| K9 | **Admin wallet holds 70% of supply** ⇒ can bond > 2/3 of the pool and control committee and full finality; chain is admin-trusted until distributed | high | critical | Accepted by user (ADR-0012): publish admin address + distribution plan; explorer shows every operator's bond | protocol-tokenomics |
| K11 | ~~cosmos/evm assumes x/staking~~ — closed by spike: 2 small interfaces stubbed | — | — | docs/spike-0009.md | — |
| K13 | Stripped-app regressions found by the contracts on devnet, both fixed: (a) no standard precompiles registered ⇒ any `ecrecover`/`sha256` call panicked the node; (b) CLI `init` skipped the app's EVM genesis defaults ⇒ no EIP-2935 contract ⇒ `BLOCKHASH(n)` = 0 for all past blocks. Any app/app.go or app/genesis.go change must keep both | low | critical | devnet genesis exercises sha256 (`consAddr`) and asserts the EIP-2935 preinstall; checkpoint opens on devnet | build-node-software |
| K12 | ~~SpikeCommittee.sol~~ — closed: deleted, replaced by real contracts | — | — | — | — |
| K14 | Windows hosts: CometBFT file ops fail on NTFS / Windows bind mounts (`priv_validator_state.json: Access is denied`, `cs.wal: permission denied` — halted 2 localnet validators) and Docker Desktop blocks run 4–5 s | medium | high | Validators run on Linux only (ops-infrastructure); Windows for development | ops-infrastructure |
| K10 | Admin wallet key compromise ⇒ 357 M stolen / chain takeover | medium | critical | Accepted (ADR-0012): single key on a hardware wallet, never on a server, never an operator key | ops-launch |
| K15 | Leaked duty key ⇒ the holder can forge a double attestation: 100 % slash + tombstone (docs/security/contracts-review.md D1) | low | high | Duty key on the node or a remote signer, never shared; `setDuty` on suspicion; owner to confirm 100 % or lower the double-attest slash before genesis | user |

## Production readiness
See [docs/readiness.md](docs/readiness.md): not ready — blockers B1 audit, B2 multi-host testnet, B3 genesis ceremony, B4 admin-allocation plan; code-side checks complete.
