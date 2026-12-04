---
sidebar_position: 2
title: Node architecture
---

# Node architecture

A Nira node is one binary, `nirad`. It embeds CometBFT and a Cosmos SDK application, and the two
talk over the in-process ABCI++ interface. This page describes the application's layers and the
order in which they run within a block.

## Layers

| Layer | Implementation | State it owns |
|---|---|---|
| Consensus and networking | CometBFT v0.39 | block store, consensus WAL, validator set, evidence pool |
| Application framework | Cosmos SDK v0.54 `baseapp` | multistore (IAVL), module stores |
| Execution | Cosmos EVM v0.7 (`x/vm`, `x/feemarket`) | EVM accounts, code, storage; base fee |
| Bridge | `x/sysvalset` | bridge parameters, the current CometBFT set, error statistics |
| Protocol rules | five system contracts | all validator, committee, randomness, finality and reward state |
| Validator messages | `duty` package (node-local) | the duty key file and the in-memory duty pool |

The Cosmos SDK modules `x/staking`, `x/slashing`, `x/distribution` and `x/gov` are **not used**.
Their functions are covered by the system contracts.

### Only Ethereum transactions

The ante handler accepts a transaction only if it carries exactly one `MsgEthereumTx` with the
Ethereum extension option. Every native Cosmos message (bank sends, staking messages,
governance) is rejected before execution. As a result, all user-initiated state changes go
through the EVM and are visible as EVM transactions and logs.

## System contracts and `SYSTEM_CALLER`

The contracts are part of the genesis state, as runtime bytecode at fixed addresses
`0x…1000`–`0x…1004`. They have no constructor, no proxy and no owner.

The bridge calls them from **`SYSTEM_CALLER` = `0xffffffffffffffffffffffffffffffffffffffe`**.
- This address has no private key, so no user transaction can have it as sender.
- Functions that change validator state check `msg.sender == SYSTEM_CALLER`, or check that the
  caller is another system contract.

Each system call:

1. runs in a **cache context**, so its writes are committed only if it succeeds;
2. has a **gas cap**: 3,000,000 for per-block calls and 30,000,000 for the epoch transition;
3. **recovers from panics**: an out-of-gas or VM error never escapes into block production;
4. on failure is logged (`system call failed`), counted in `nira_system_call_failures_total`
   and recorded in bridge statistics. **The block still commits.**

System-call gas is not charged to anyone and does not count against the block gas limit.

## Order of execution within a block

CometBFT drives the application through ABCI++ calls. For a block at height *h*:

```mermaid
sequenceDiagram
  participant Prop as Proposer
  participant Val as Committee members
  participant App as Application
  Prop->>App: PrepareProposal(h)
  App-->>Prop: validator messages first, then EVM txs
  Prop->>Val: proposal
  Val->>App: ProcessProposal(h)
  App-->>Val: ACCEPT or REJECT
  Note over Val: prevote, precommit, commit
  Val->>App: FinalizeBlock(h)
  App->>App: PreBlocker, BeginBlock, transactions, EndBlock
  Val->>App: Commit
```

| Step | Nira-specific behaviour |
|---|---|
| **PrepareProposal** | the proposer takes up to 256 validator messages (≤ ¼ of block bytes) from its duty pool and places them first; the remaining space is filled from the EVM mempool |
| **ProcessProposal** | each committee member checks the validator messages statelessly: format, signature, expiry window, duplicates, count; any violation rejects the proposal |
| **PreBlocker** | upgrade handling; the block's validator messages are handed to the bridge |
| **BeginBlock (bridge)** | 1. `STAKING.recordSigners(h−1, signers)` 2. `STAKING.applyEvidence(offenders)` 3. `FINALITY.openCheckpoint(h−1)` if `h−1` is a checkpoint height 4. execute the validator messages |
| **Transactions** | EVM transactions in block order |
| **EndBlock (bridge)** | 1. sweep collected fees to RESERVE 2. on the last block of an epoch, `COMMITTEE.onEpochEnd(e)`, validate the result and return CometBFT validator updates 3. log the block summary |
| **Commit** | state is persisted; the node's validator-message runner is notified |

## The bridge

The bridge (`x/sysvalset`) is the only native code that touches validator state. It has three
jobs:

1. **Input.** It translates consensus facts into contract calls:
   - commit signatures from `LastCommit`, as CometBFT consensus addresses;
   - double-sign evidence;
   - checkpoint heights;
   - validator messages.
2. **Output.** It turns the committee that `COMMITTEE.onEpochEnd` returns (consensus keys and
   operator addresses) into CometBFT `ValidatorUpdate`s, with power 1 for members and 0 for
   removed members.
3. **Fee sweep.** It moves the fee collector's balance to RESERVE every block, so no fee is ever
   burned.

Before it applies a new committee, the bridge validates it independently of the contracts:

| Check | Rule |
|---|---|
| V1 | 1 ≤ size ≤ `COMM_SIZE` |
| V2 | every key is a 32-byte ed25519 public key |
| V3 | no duplicate keys |
| V4 | members added + members removed, compared with the current set, within the change cap |

If a check fails, or `onEpochEnd` reverts, the whole epoch transition is rolled back. The previous
committee stays in office and the failure is recorded. The bridge **never chooses** validators
itself.

## Read path

The node serves protocol state through a cached explorer service:

- REST `/nira/v1/*` on port 1317;
- JSON-RPC `nira_*` on port 8545.

The service runs view calls against the latest committed state and caches results per height, so
reads never touch block execution. See [REST API](../api/rest-api).
