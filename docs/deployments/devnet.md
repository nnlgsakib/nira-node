# Deployment record — local devnet

- Network: first single-node run (2026-12-04, pre-rename `evmpos-devnet-1`, EVM chain id 262144). Superseded: the devnet is now `nira_9988991-1` / 9988991 (ADR-0011); current runs: `docs/deployments/localnet.md`
- Date: 2026-12-04
- How (now): `python chain/scripts/localnet.py --bin <nirad> --out <dir> --nodes 1` then `nirad start --home <dir>/node0`
- Binary: `chain/` built with go 1.25.10, cosmos/evm v0.7.4 (no git commit yet: repo not under version control)
- Contracts: genesis predeploys from `chain/contracts/out` (solc 0.8.39, prague, via_ir, 200 runs, `bytecode_hash = none`); runtime hashes in `docs/contracts-report.md`

## Addresses
| Item | Address |
|---|---|
| SYSTEM_CALLER (no key) | 0xffffFFFfFFffffffffffffffFfFFFfffFFFfFFfE |
| SystemStaking | 0x0000000000000000000000000000000000001000 |
| SystemCommittee | 0x0000000000000000000000000000000000001001 |
| SystemRandom | 0x0000000000000000000000000000000000001002 |
| SystemFinality | 0x0000000000000000000000000000000000001003 |
| SystemReserve | 0x0000000000000000000000000000000000001004 |
| ed25519 precompile | 0x0000000000000000000000000000000000000E25 (not built, Q14) |
| Admin / dev key (devnet only) | 0xf39Fd6e51aad88F6F4ce6aB8827279cffFb92266 (Anvil #0 — public key, never use outside devnet) |

## Genesis
| Holder | Amount |
|---|---|
| SystemReserve | 153,000,000 |
| SystemStaking (1 genesis bond) | 100,000 |
| Admin (dev key) | 356,900,000 |
| **Total** | **510,000,000** (asserted by the script) |

x/sysvalset params: epoch_length 20 (devnet; production 1,800), fin_interval 300 (must equal `Sys.FIN_INTERVAL`), block_gas 3 M, epoch_gas 30 M, max_size 100, max_change 33. The genesis validator is registered by `COMMITTEE.initGenesis`; the CometBFT set is the set the contract returns.

## Checks run
| Check | Result |
|---|---|
| Blocks without x/staking, contract-driven validator set | pass — CometBFT key == `getCommittee()` key, power 1 |
| Epoch transitions | pass — `currentEpoch` advances every 20 blocks |
| Rewards | pass — accrued after 2 epochs = 2,576.17 coin (exact formula); `claim` pays |
| Commit-reveal | pass — mix changes, no penalty after reveal |
| `register` | reverts `ErrBadPoP` (0xd4f902a4) — expected until Q14 |
| Total supply | 510,000,000 × 10¹⁸ before and after txs |
| Checkpoint 300 / attest | pass — opened at 301 with hash == RPC block hash, eligible 1, budget 91.99 coin; EIP-712 attestation (operator key, `cast wallet sign --no-hash` of `digest(300, hash)`) accepted; `lastFinalized()` = (300, 0xa652…e8b3) |

## Incidents
- Node bugs found by the contracts (fixed, K13): no standard precompiles registered (`initGenesis` panicked on sha256); `init` skipped the app's EVM genesis defaults, so the EIP-2935 history contract was missing and `BLOCKHASH(n)` returned 0 (first checkpoint failed to open). After the fix EVM `blockhash(n)` == RPC block hash.
- Height 257: `CONSENSUS FAILURE … rename priv_validator_state.json: Access is denied` — Windows file locking during CometBFT's atomic rename (not chain logic). Restarted, resumed from 257. Validators must run on Linux (ops-infrastructure).
- Block interval ~1–4 s with `timeout_commit = 1s` on this Windows host; not representative.
