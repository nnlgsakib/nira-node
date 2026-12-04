# ADR-0010: Custom `x/sysvalset` module replaces x/staking; reduced module set

- Status: accepted — option A confirmed by spike (docs/spike-0009.md)
- Date: 2026-12-04
- Written by: design-stack-selection
- Related: ADR-0002, ADR-0007, BRIDGE spec, EXEC spec, INV-BRIDGE-1..5, INV-EXEC-2, INV-EXEC-4, INV-TOKEN-1

## Context
Cosmos SDK allows only one module to return validator updates. The BRIDGE spec needs those updates to come from the EVM committee contract. The chain has no delegation, no inflation, no on-chain gov, no IBC (Q4 assumed), and no native user messages (Q8).

## Options considered
| Option | Pros | Cons |
|---|---|---|
| A. Remove x/staking, x/distribution, x/slashing, x/mint, x/gov, x/evidence, x/erc20, IBC; add `x/sysvalset` | Smallest attack surface; no dead modules holding state; nothing can mint | cosmos/evm assumes some staking interfaces (vm keeper, JSON-RPC coinbase) — must be satisfied by x/sysvalset |
| B. Keep x/staking compiled with empty validator set, strip its EndBlocker | Fewer interface gaps | Dead module + params + accounts; mistakes could resurrect native staking |
| C. Keep x/staking as truth, mirror into contracts | Uses battle-tested code | Violates R-C3 / ADR-0002 |

## Decision
Option A, fallback B if the spike shows cosmos/evm cannot run without x/staking.

Kept modules: x/auth, x/bank, x/consensus, x/upgrade, x/vm, x/feemarket, x/sysvalset (new). Precompiles: only the custom ed25519-verify precompile (and p256 if free); all staking/distribution/gov/slashing/ics/erc20 precompiles disabled.

`x/sysvalset` responsibilities:
- BeginBlock: system calls `RecordSigners`, `ApplyEvidence` (from CometBFT misbehaviour in the FinalizeBlock request), `OpenCheckpoint`; gas-capped, revert-isolated (cached context, discard on error).
- EndBlock: at epoch boundary call `OnEpochEnd`, validate (V1–V4), return ValidatorUpdates (power 1). Sweep the fee collector balance to RESERVE every block (no burn).
- Implement the staking-keeper interface subset cosmos/evm needs (consensus address → operator EVM address for coinbase / proposer).
- Ante handler allowlist: only `MsgEthereumTx` accepted from users (INV-EXEC-4); SYSTEM_CALLER can never sign.
- Genesis: predeploy system contracts, genesis committee, bank balances (RESERVE 153 M, admin vesting/multisig 357 M), assert total supply == 510 M.

## Consequences
- No coin can be minted after genesis (no x/mint, bank minter permissions only for x/vm's internal needs — to be audited, INV-TOKEN-1).
- Upgrades without x/gov: coordinated halt-height + new binary with an upgrade handler (Q17, ops-upgrades).
- Cosmos-native tooling that expects x/staking (explorers, Keplr staking UI) won't show validators; our explorer reads contract events instead.

## Revisit when
Spike shows option A needs patches to cosmos/evm itself (then prefer B over forking cosmos/evm).
