# System contracts — build report

- Date: 2026-12-04
- Code: `contracts/src` — `System.sol` (addresses, parameters, types), `SystemStaking.sol` (STAKE), `SystemCommittee.sol` (COMM), `SystemRandom.sol` (RAND), `SystemFinality.sol` (FIN), `SystemReserve.sol` (TOKEN)
- Toolchain: Foundry (forge 1.7.1), solc 0.8.39, `evm_version = prague` (cosmos/evm v0.7.4 default: Prague on, Osaka off), `via_ir = true`, optimizer 200 runs, `bytecode_hash = none`, OpenZeppelin Contracts 5.7.0 (`ECDSA`, `ReentrancyGuardTransient` only)
- Spec versions implemented: STAKE/COMM/RAND/FIN/TOKEN 0.1 plus the deviations below (specs bumped to 0.2)

## Design constraints from the platform
- **Genesis predeploys, not deployments.** Runtime code is placed at fixed addresses in genesis; constructors never run. Therefore no constructors, no immutables (checked by `scripts/localnet.py`), no proxies. OZ `EIP712` is not used (it caches the domain in immutables); the domain separator is computed per call.
- **Parameters are constants** in `System.sol` (`library Sys`). A parameter change ships new code in a chain upgrade (ADR-0005), so there is no setter and no admin role anywhere.
- **Bridge entry points** (`onlySystem`, `0xff…fe`, no key): `STAKING.recordSigners`, `STAKING.applyEvidence`, `COMMITTEE.onEpochEnd`, `COMMITTEE.initGenesis`, `COMMITTEE.recover`, `FINALITY.openCheckpoint`. Contract-to-contract calls are restricted with `onlyFrom(<fixed address>)`.

| Contract | Address | Runtime size | sha256(runtime)[:16] |
|---|---|---|---|
| SystemStaking | 0x…1000 | 10,369 B | 110a3528ac79b975 |
| SystemCommittee | 0x…1001 | 9,187 B | 0efc32878408f84b |
| SystemRandom | 0x…1002 | 3,129 B | 884798e57cab0913 |
| SystemFinality | 0x…1003 | 3,956 B | 8a55239eb779566c |
| SystemReserve | 0x…1004 | 2,148 B | e2a3a18f7dba688a |
| ed25519 precompile (Go, `precompiles/ed25519`) | 0x…0E25 | — | — |

## Tests — `forge test`: 56 passed, 0 failed
| Suite | Tests | Covers |
|---|---|---|
| StakingTest | 23 | STAKE C1–C5 of every op, A1–A8, auth of every system/internal entry point (INV-BRIDGE-3), activation batching, evidence idempotence |
| CommitteeTest | 9 | COMM A1 (rotation 25), A2 (40 jailed → 33 removed, 7 deferred), A4, underfill growth, determinism (INV-COMM-6), uniform draw chi-square (A6), fuzz `uniform` range, gas |
| RandomTest | 7 | RAND A1–A5, INV-RAND-1/2/3/4/5, degraded seed |
| FinalityTest | 9 | FIN C1–C5, A1–A4 scaled, malleable-signature rejection, garbage signatures, attester pay ≤ budget, no attestations ⇒ epochs continue (INV-FIN-5) |
| ReserveTest | 5 | TOKEN A2/A3 exact split with dust, claim + checks, allocation never exceeds pot, payout capped at free reserve, fuzz settle never overpays |
| InvariantTest | 4 invariants × 128 runs × 64 calls | INV-STAKE-1/2/4/6, INV-COMM-1/2/3, INV-TOKEN-1 (contract level), INV-TOKEN-2; handler: register, ready, exit, withdraw, unjail, commit, claim, evidence, epoch end with random absentees |

Gas (cold storage, `vm.cool`): `recordSigners` with 150 signers 0.92 M (cap 3 M); worst-case epoch transition (100 seated, 40 jailed, 100 missed reveals, 300 ready, 100 activations, 100 exits) 10.3 M (cap 30 M).

Coverage (`forge coverage --ir-minimum`): 96.6 % lines, 88.2 % branches. Uncovered lines were read: assembly length-trims (not instrumented, executed) only, after the guard/view tests were added.

## On-chain check (single-node devnet, `scripts/localnet.py`)
Genesis registers the validator through `COMMITTEE.initGenesis`; CometBFT key == contract committee key, power 1; epochs advance every 20 blocks; RESERVE accrual after 2 epochs = 2,576.17 coin = 2 × 70 % × 153 M × 12,027 ppb exactly; `claim` pays out; commit → reveal changes the mix with no penalty; `register` reverts `ErrBadPoP` (no ed25519 precompile yet); total supply stays 510,000,000 × 10¹⁸; checkpoint 300 opened with the RPC block hash and finalised by an EIP-712 attestation (`docs/deployments/devnet.md`).

## Static analysis triage
`check_contracts.py`: 6 × `packed-hash` — **false positive**: every `abi.encodePacked` has at most one dynamic argument and it is a constant literal, so encodings cannot collide.

`forge lint`: clean (2 `incorrect-shift` = intended `1 << n`; 2 `unsafe-typecast` bounded: slash amount ≤ bond, checkpoint budget ≤ supply < 2¹²⁸ — annotated in code).

Slither 102 detectors (final run):
| Finding | Verdict |
|---|---|
| High `arbitrary-send-eth` `_send` | false positive: only `withdraw` sends to `msg.sender` (its own operator), otherwise RESERVE |
| High `reentrancy-eth` `_slash` / `onEpochEndStake` | **fixed** (structural): `_slash` is effects-only; the slashed sum is sent to RESERVE once, after all effects |
| Medium `unused-return` `_signer` | **fixed**: a malformed signature recovered to `address(0)`, which equals the operator of an unknown id; now reverts `ErrBadSig` (test `test_garbageSig_unknownId`) |
| Medium `reentrancy-no-eth` (6), Low `reentrancy-benign/events`, `calls-loop` | false positive: callees are the system contracts at fixed addresses, code fixed by chain upgrade; loops bounded by params |
| Medium `divide-before-multiply` `settleEpoch` | accepted: order is the spec's rounding rule (release rounded down, then split rounded down; dust stays in reserve) |
| Medium `incorrect-equality` `amt == 0`, `uninitialized-local` | false positive |
| Low `events-maths` `payAttester` | accepted: `Attested` event in FINALITY carries the same information |
| Informational assembly / costly-loop / low-level-calls | accepted: array length trims; counters in bounded loops; ETH transfers + precompile staticcall |

Aderyn: not run (not installed) — to do before audit.

## Spec deviations (specs updated to v0.2)
1. COMM S6: a forced removal is allowed if the committee **after adding the drawn replacements** stays ≥ `min_size` (v0.1 checked before adds, so a 4-member committee could never drop a jailed member even with replacements ready). INV-COMM-2 unchanged.
2. COMM: `pendingRemoval` is not stored; deferred members are re-derived from status each epoch (a deferred member that unjailed in between stays).
3. COMM: the contract epoch counter advances only on a successful transition; the bridge's epoch argument is advisory. A failed transition extends the epoch instead of desynchronising the contracts.
4. COMM A3 (50 seated at once) conflicts with INV-COMM-4: additions are capped at `max_change` (33) per epoch; the rest join next epoch.
5. STAKE: activations and exits are FIFO queues processed ≤ 100 each per epoch (bounded epoch gas). A registration burst > 100 activates over several epochs.
6. STAKE: `readyMark` → per-validator `readyEpoch`; `signedCount` → per-validator `(signEpoch, signCount)` slot; downtime threshold uses the number of blocks actually recorded in the epoch (`epochBlocks`).
7. STAKE: `tombstoned` is a sticky flag; evidence on an Unbonding validator keeps it Unbonding (with the bond slashed) rather than re-queueing.
8. RAND: one running `mix` (no per-epoch map); genesis `mix0 = keccak256("GENESIS" ‖ chainId)` (the genesis block hash is not available in the EVM at InitChain).
9. TOKEN: the attester pot is allocated per checkpoint at open (`allocateCheckpoint`), so payouts stay ≤ the pot even when an epoch runs long; committee rewards go to the committee of e plus members removed at the previous transition (they sign ~2 blocks of e).
10. BRIDGE S2: evidence is passed in chunks of 16 per system call in the same block (no native queue needed).

## Changes after the first report (2026-12-04)
- Network parameters split into `src/params/{mainnet,devnet}/Params.sol` (remapping `params/`); `FOUNDRY_PROFILE=devnet` builds `out-devnet` (committee 7, epoch 60, fin 30). Tests run on the mainnet profile.
- Explorer views (read-only): `SystemStaking.getValidators(fromId, count)` (≤ 200 per call), `SystemReserve.accruedOf(ids)`. Test `ExplorerViewTest`. 57 tests pass. Runtime hashes in the table above predate these views.
- Q14 closed: the ed25519 precompile is built; `register` with a real proof of possession succeeds on chain.
- Q11 closed by ADR-0012 (single admin address): no AdminVesting contract.

- ADR-0013 in-node duties: `Validator.duty` (slot 4), `register(key, pop, duty)`, `initGenesis(ops, keys, duties)`,
  `setDuty`, `idOfDuty`, `dutyOf(signer, height)`, `markReady` (FINALITY only), `unjailByDuty`; `signalReady` removed;
  RAND commit/reveal resolve the caller with `idOfDuty`; FIN attest verifies the duty key, calls `markReady`, and
  double-attest evidence attributes retired duty keys by height. New tests: `test_markReady_onceAndOnlyWhenDrawable`,
  `test_duty_bindingRules`, `test_unjailByDuty`, `test_dutyKey_onlyAndRotation`. **59 tests pass** (incl. invariants).
  Runtime sizes: STAKING 12,723 B, FINALITY 4,377 B, RANDOM 3,159 B (limit 24,576).
- Gap closing (2026-12-04): STAKING inactivity rule (`lastAttestEpoch`, bounded sweep `INACTIVITY_SCAN` = 256 with a
  finality guard, permissionless `reportInactive`, `SlashKind.Inactivity` at 0 %); COMMITTEE `recover(haltHeight,
  signers)` (bridge entry point, InitChain of a recovery genesis only). New tests: `Inactivity.t.sol` (4),
  `Recovery.t.sol` (3), `Scale.t.sol` (mainnet profile, cold storage via `vm.cool`: worst-case epoch transition
  11,691,485 gas of the 30 M cap; `recordSigners` with 133 signers 795,505 gas of 3 M). **68 tests pass.**
  Runtime sizes: STAKING 14,241 B, COMMITTEE 11,649 B, FINALITY 4,377 B, RANDOM 3,159 B, RESERVE 2,470 B (limit 24,576).

## Open before audit
- Aderyn run; Halmos/symbolic check of `_uniform` and S6 caps.
- Re-run Slither on the new views; refresh the runtime hash table from the frozen commit.
