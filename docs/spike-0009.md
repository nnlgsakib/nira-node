# Spike report — ADR-0009 / ADR-0010

- Date: 2026-12-04
- Code: `chain/` (Go module `evmpos`, binary `evmposd`), contract `chain/contracts/src/SpikeCommittee.sol`, devnet script `chain/scripts/devnet.py`
- Base: cosmos/evm v0.7.4 `evmd`, cosmos-sdk v0.54.3, cometbft v0.39.3, go 1.25.10, Windows 11 (CGO via ucrt64 gcc)

## Results

| # | Goal (ADR-0009) | Result | Evidence |
|---|---|---|---|
| 1 | Run without x/staking, distribution, slashing, mint, gov, evidence, erc20, IBC, authz, feegrant, vesting | **PASS** | Single-node devnet produced blocks to height 100+. x/vm needs only `StakingKeeper` (7 methods) and `Erc20Keeper` (1 method); both satisfied by `x/sysvalset/staking_iface.go` and `noErc20` in `app.go` |
| 2 | Gas-capped system call into a genesis contract, failure isolated | **PASS** | `recordSigners` every block (`blocksRecorded` == height−1). Revert path: rejected epoch leaves contract state untouched (`lastEpoch` stayed 0). Out-of-gas (block_gas = 3,000): panics recovered, chain continued to height 19+ |
| 3 | EndBlock returns validator updates read from the contract | **PASS (single node)** | Bad set (duplicate key) → `V3` rejection, contract rolled back (`pending` stayed true). Good set → accepted at epoch 5, CometBFT `/validators` shows the key with power 1. Real rotation across nodes not yet shown (see open items) |
| 4 | ed25519-verify precompile | **NOT DONE** | Q14 still open |
| 5 | Fees not burned, swept to RESERVE | **PASS** | Dev account spent 52,755,372,105 aevmpos; RESERVE received exactly 52,755,372,105; fee collector empty; total supply unchanged (1,000,000 × 10^18) |
| + | Only Ethereum txs accepted (INV-EXEC-4) | **PASS** | `tx bank send` → `code 6: only Ethereum transactions are accepted` |
| + | block.coinbase from the bridge | **PASS** | `miner` of latest block = operator from sysvalset genesis |
| + | `ValidateSet` V1–V4 | **PASS** | `go test ./x/sysvalset/` |

Decision: ADR-0009 option A and ADR-0010 option A **confirmed**. Fallback (dormant x/staking) not needed. K11 closed.

## Findings to carry into the build
1. Every predeployed EVM contract needs an auth `BaseAccount` in genesis, or x/vm InitGenesis panics.
2. `config.toml` `mempool.type` must be `"app"` (Krakatoa app-side mempool); `start` needs `--chain-id` (or client.toml) — fold into genesis/launch tooling.
3. `CallEVMWithData` needs a non-nil `StateDB` (`statedb.New(ctx, evmKeeper, NewEmptyTxConfig())`).
4. Out-of-gas inside an internal EVM call panics (`ReadFlat`), not an error: the `recover` in `systemCall` is required, not optional.
5. A committee rejected by the bridge rolls back the contract's entire epoch transition (state written only after validation). This matches BRIDGE §5 S3 "roll back the whole OnEpochEnd state".
6. EVM chain id defaults to 262144 — must be set (Q1).
7. `genesis gentx` / `collect-gentxs` CLI commands are still wired via genutil but meaningless — remove in build.
8. Contract signer counting keys on consensus address (sha256(pubkey)[:20]); STAKE spec's `consAddrOwner` matches this.

## Open items (before testnet)
- Q14 ed25519 precompile (spike step 4).
- 4-node localnet: rotate a committee member between real nodes; confirm h+2 switch and no missed blocks (CONS A3).
- Evidence (`ApplyEvidence`) and checkpoint (`OpenCheckpoint`) system calls — same pattern as `recordSigners`.
- Replace `SpikeCommittee` (anyone can call `setNext`) with the real STAKE/COMM/RAND/FIN/RESERVE contracts — **SpikeCommittee must never ship**.
