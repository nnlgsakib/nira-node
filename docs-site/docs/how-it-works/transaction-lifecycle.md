---
sidebar_position: 3
title: Transaction lifecycle
---

# Transaction lifecycle

This page follows a user's Ethereum transaction from signing to finality.

## 1. Submission

A wallet signs a standard Ethereum transaction for EVM chain id **9988990** (mainnet) and submits
it with `eth_sendRawTransaction` to any node's JSON-RPC (port 8545). Supported types are legacy,
EIP-2930, EIP-1559 and EIP-7702, as supported by Cosmos EVM. The node wraps the transaction in a
Cosmos `MsgEthereumTx` envelope. This is internal and invisible to the user.

## 2. Mempool admission

Nira uses the Cosmos EVM **application mempool**: CometBFT runs in `mempool.type = "app"` mode and
delegates storage and ordering to the application. Admission checks are the Ethereum ones:

| Check | Rule |
|---|---|
| Signature | valid secp256k1 signature for the chain id |
| Nonce | not below the account's nonce; future nonces are queued |
| Balance | covers `value + gas × fee cap` |
| Gas | ≤ the block gas limit (30,000,000) |
| Price | ≥ the pool's price floor, and for EIP-1559 a fee cap ≥ the current base fee |

Admitted transactions are gossiped to peers.

## 3. Fees

Nira uses EIP-1559 (`x/feemarket`):

| Parameter | Value |
|---|---|
| Initial base fee | 1 gwei |
| Elasticity multiplier | 2 (target = half the block gas limit) |
| Base fee change denominator | 8 (±12.5 % per block at most) |
| Global minimum gas price | 0 |

Unlike Ethereum, **no part of the fee is burned**. The whole fee, base fee and tip, is collected,
and the bridge sweeps it to the RESERVE contract at the end of every block. It then returns to
validators as rewards (see [Rewards and fees](rewards-and-fees)).

## 4. Inclusion

When a committee member is the proposer for height *h*, PrepareProposal reaps transactions from
its mempool by priority within the block's byte and gas limits. Validator messages, if any, come
first. Committee members validate the proposal in ProcessProposal and vote (see
[Consensus](consensus)).

## 5. Execution

During FinalizeBlock the transaction runs on the EVM with the Prague rule set:

- The ante handler re-checks signature, nonce and balance, and deducts the fee.
- The EVM executes the call. Calls to the system contracts' public functions (for example
  `STAKING.register`) are ordinary contract calls.
- Logs and receipts are produced. Events from system contracts are also decoded into the node log
  (module `nira`).
- Unused gas is refunded according to Ethereum rules.

## 6. Finality

| Tier | When | Guarantee |
|---|---|---|
| **Committed** | as soon as the block is committed (≈ 2 s) | irreversible unless more than 1/3 of the *committee* is Byzantine |
| **Checkpoint-final** | when the next checkpoint at or above the block's height is final (≤ 300 blocks plus attestation time) | irreversible unless more than 1/3 of the *whole validator pool* signs conflicting checkpoints, all of whom are then slashable |

Applications decide which tier they need. Exchanges and bridges moving large values should wait
for checkpoint finality (`nira_lastFinalized`). See [Checkpoint finality](checkpoint-finality).

## Hashes

A block's hash is its CometBFT header hash. The same value is returned as `hash` by
`eth_getBlockByNumber`, is available to contracts as `BLOCKHASH`, and is stored in the EIP-2935
history contract. Recomputing an Ethereum-style header hash from the RPC fields gives a
**different** value, so tools must use the returned `hash` field.
