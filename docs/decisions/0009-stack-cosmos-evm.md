# ADR-0009: Stack — Cosmos EVM v0.7.4 (Cosmos SDK v0.54.3, CometBFT v0.39.3), built from the `evmd` reference app

- Status: accepted — spike passed 2026-12-04 (docs/spike-0009.md); step 4 (ed25519 precompile) open
- Date: 2026-12-04
- Written by: design-stack-selection
- Related: R-C1, R-C2, R-C3, ADR-0002, ADR-0010, Q10 (assumed: team writes Go + Solidity)

## Context
User constraint R-C1 fixes Cosmos SDK + CometBFT; R-C2 requires Ethereum tooling; R-C3 puts validator logic in EVM system contracts with a thin native bridge (ADR-0002).

## Sources checked (2026-12-04, GitHub releases API + go.mod)
| Repo | Latest | Licence | Notes |
|---|---|---|---|
| cosmos/evm | v0.7.4 (2026-11-02); v0.6.5 (2026-11-13) | Apache-2.0 | v0.7.4 go.mod pins **cosmos-sdk v0.54.3, cometbft v0.39.3**, go-ethereum → cosmos/go-ethereum v1.17.2-cosmos-0. (The chainskills catalog's "v0.7 = SDK 0.55 / CometBFT 0.40" is not what v0.7.4 pins — trust go.mod.) Chain config has `OsakaTime`. Precompiles in v0.7.4: bank, bech32, callbacks, distribution, erc20, gov, ics02, ics20, p256, slashing, staking, werc20 — **no ed25519** |
| cosmos/cosmos-sdk | v0.55.1, v0.54.5 (2026-11-14) | Apache-2.0 | active |
| cometbft/cometbft | v0.40.0, v0.39.4, v0.38.26 | Apache-2.0 | active |
| ignite/apps evm | v0.2.0 → cosmos/evm v0.6.0, SDK v0.53.6, CometBFT v0.38.21 | — | what the stack-cosmos-evm adapter verified |
| ava-labs/avalanchego | v1.15.3 | BSD-3-Clause | reference only (filtered out) |

## Hard filters
| Filter | Removed |
|---|---|
| R-C1 Cosmos SDK + CometBFT | Substrate, Avalanche L1 (note: its ACP-99 ValidatorManager contracts fit R-C3 natively — the user's constraint costs us the bridge module), geth/reth forks, BSC-style, all rollups, custom CometBFT app without SDK |
| R-C2 EVM primary interface | Cosmos SDK + CosmWasm, plain Cosmos SDK |
| ADR-0001 own validator set | contracts on an existing chain, ICS consumer chain |

Survivors: A = cosmos/evm v0.7.4 from its `evmd` app; B = Ignite scaffold + Ignite EVM app (cosmos/evm v0.6.0).

## Scores (1–5)
| Criterion (weight) | A: cosmos/evm v0.7.4 (evmd) | B: Ignite EVM app (v0.6.0) |
|---|---|---|
| Requirement fit (3) | 4 — Osaka-era geth 1.17 fork | 3 — older geth 1.16 fork; Q12 fork older |
| Customisability (3) | 4 — evmd is a plain app.go; removing x/staking & co. is direct | 3 — scaffold wires many staking-dependent modules to strip |
| Security model fit (3) | 4 — CometBFT BFT, own set | 4 — same |
| Finality/latency (2) | 4 — single-block finality | 4 |
| Throughput (2) | 4 — Krakatoa app-side mempool, optional Block-STM | 3 — legacy mempool |
| Ecosystem (2) | 4 — MetaMask/Foundry/Hardhat | 4 |
| Team fit (2) | 4 — Go + Solidity (assumed) | 4 |
| Maturity (3) | 3 — newer line | 4 — longer in production |
| Time to market (2) | 3 — no scaffolder | 4 — `ignite evm add` |
| Operational burden (2) | 3 | 3 |
| Cost (2) | 3 | 3 |
| Interop (1) | 4 | 4 |
| Licence (1) | 5 — Apache-2.0 | 5 |
| Decentralisation path (2) | 4 | 4 |
| Upgrade agility (1) | 4 — current line | 3 — forced v0.6→v0.7 state-breaking migration soon |
| **Weighted total** | **116** | **112** |

Sensitivity: A stays ahead if time-to-market weight goes 2→4 (122 vs 120); B wins only if maturity weight rises by ~4. The choice depends on preferring the current release line over the adapter-verified scaffold. In production mode, avoiding a forced migration right after launch decides it.

## Decision
A: build the node from cosmos/evm v0.7.4 `evmd`, with the module set reduced per ADR-0010. Keep CometBFT at the version cosmos/evm pins (v0.39.3).

## Spike (required before build, 1–2 weeks)
Riskiest part: running cosmos/evm **without x/staking** and with a custom module as the only validator-update source. Spike must show:
1. evmd boots and produces blocks with x/staking, x/distribution, x/slashing, x/mint, x/gov, x/evidence, x/erc20, IBC removed (x/vm's staking-keeper dependency satisfied by our module).
2. A system call from a BeginBlocker/EndBlocker into a genesis contract, gas-capped, with revert isolation.
3. EndBlocker returning ValidatorUpdates read from the contract; committee change applied at h+2.
4. ed25519-verify custom precompile (Q14).
5. Fees collected without burn and swept to RESERVE.
If (1) fails, fallback: keep x/staking compiled in but with no validators and our module as the sole update source (ADR-0010 option B).

## Consequences
- Version pin: cosmos/evm v0.7.4, cosmos-sdk v0.54.3, cometbft v0.39.3, go 1.25.x. Bumping any is a coordinated upgrade.
- The stack-cosmos-evm adapter was verified on v0.6.0 via Ignite; its rough-edges list (denom, 18 decimals, EVM chain id, coin type 60, finite block gas) still applies, wiring details must be read from v0.7.4 code (Q16).
- Hard to change later: EVM chain id, denom, decimals, coin type, system contract addresses.

## Revisit when
Spike step 1 fails; or cosmos/evm ships a release pinned to SDK v0.55 / CometBFT v0.40 before testnet (consider moving up then).

## Update 2026-12-12
Moved to cosmos/evm v0.7.5 (security release, state-breaking), cosmos-sdk v0.54.5, CometBFT v0.39.4, Go 1.26. v0.7.5 turns on Osaka in its default chain config and removes `NoCheckProposalTxVerifier`: proposals now run the ante handler on every tx. Existing networks switch at a halt height ([upgrades runbook](../operations/upgrades.md)).
