# ADR-0011: Network identity — Nira Chain

- Status: accepted (user, 2026-12-04) — closes Q1
- Date: 2026-12-04

## Decision
| Item | Value |
|---|---|
| Chain name | Nira Chain |
| Coin | NIRA, 18 decimals, base denom `anira` |
| Bech32 prefix | `nira` (Cosmos-side addresses only; users see 0x addresses) |
| Binary / home | `nirad`, `~/.nira` |
| Mainnet | EVM chain id **9988990**, Cosmos chain id `nira_9988990-1` |
| Devnet | EVM chain id **9988991**, Cosmos chain id `nira_9988991-1` |
| Testnet | EVM chain id **9988992**, Cosmos chain id `nira_9988992-1` |

The Cosmos chain id embeds the EVM chain id (`nira_<evm id>-<revision>`). `nirad init --chain-id`
writes the matching `evm-chain-id` to app.toml, and the node refuses to start if they differ
(`app/app.go`), so a node can never sign or accept transactions for the wrong network.

Contract parameters per network: mainnet and testnet use `contracts/src/params/mainnet`
(committee 100, epoch 1,800 blocks); the devnet uses `contracts/src/params/devnet` (committee 7,
epoch 60 blocks) so a 10-node network exercises rotation in minutes. `localnet.py` refuses the
devnet profile on any other chain id.

## Consequences
- Chain ids 9988990–9988992 should be checked against chainlist.org before mainnet and registered there.
- Changing the revision (`-1`) is a hard fork (new chain id for CometBFT, same EVM chain id).
