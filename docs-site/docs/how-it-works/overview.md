---
sidebar_position: 1
title: Overview
---

# How Nira works: overview

This section describes Nira's protocol from first principles: what each component does, the data
it keeps, when it runs, and how the components depend on one another. Read the pages in order.
Each page builds on the ones before it.

## The problem Nira's design addresses

A proof-of-stake chain has to answer four questions:

1. **Who may produce and vote on blocks?** (the validator set)
2. **How does that set change over time?** (entry, exit, rotation, punishment)
3. **When is a block irreversible?** (finality)
4. **Where do these rules live, and who can change them?** (implementation and governance)

Most Cosmos SDK chains answer them with native Go modules (`x/staking`, `x/slashing`,
`x/distribution`): the validator set is the top-N by delegated stake, and finality is CometBFT's
commit. Nira answers them differently:

| Question | Nira's answer |
|---|---|
| Who validates | any account that locks a fixed bond of 100,000 NIRA; every validator has equal weight |
| Who produces blocks | a **committee** of up to 100 validators, re-drawn in part every epoch with an on-chain random beacon |
| When a block is final | in two tiers: CometBFT commit by the committee (each block), then **checkpoint finality** by more than 2/3 of *all* validators (every 300 blocks) |
| Where the rules live | in five **system contracts** in EVM state; a thin native module (the *bridge*) connects them to CometBFT |
| Who can change them | no one at runtime; only a coordinated chain upgrade |

## Components

```mermaid
flowchart TB
  subgraph node["nirad process"]
    direction TB
    cmt["CometBFT<br/>P2P, mempool gossip, BFT consensus"]
    abci["ABCI++ application<br/>Cosmos SDK baseapp"]
    evm["Execution layer<br/>Cosmos EVM, Prague rules"]
    bridge["Bridge module<br/>x/sysvalset"]
    vm["Validator-message layer<br/>duty key, duty pool, runner"]
    api["Read APIs<br/>JSON-RPC, REST, metrics"]
  end
  subgraph state["EVM state"]
    staking["STAKING"]
    committee["COMMITTEE"]
    random["RANDOM"]
    finality["FINALITY"]
    reserve["RESERVE"]
  end
  cmt <--> abci
  abci --> evm
  abci --> bridge
  bridge -->|system calls| state
  evm -->|user calls| state
  vm -->|validator messages| cmt
  api -->|views| state
```

| Component | Responsibility | Page |
|---|---|---|
| CometBFT | orders blocks among committee members; Byzantine fault tolerant up to 1/3 | [Consensus](consensus) |
| Execution layer | runs Ethereum transactions and system calls against EVM state | [Transaction lifecycle](transaction-lifecycle) |
| Bridge (`x/sysvalset`) | feeds consensus facts into the contracts; turns contract output into CometBFT validator updates | [Node architecture](node-architecture) |
| STAKING | validator registry, bonds, keys, status, readiness, slashing | [Validator registry](validator-registry) |
| COMMITTEE | epoch transition and committee selection | [Epochs](epochs), [Committee selection](committee-selection) |
| RANDOM | per-epoch commit-reveal random beacon | [Random beacon](random-beacon) |
| FINALITY | checkpoints, attestations, double-attestation evidence | [Checkpoint finality](checkpoint-finality) |
| RESERVE | reward pool, fee and slash sink, reward accounting | [Rewards and fees](rewards-and-fees) |
| Validator-message layer | delivers validator-signed messages (attestations, randomness) without fees | [Validator messages](validator-messages) |

## Time structure

Nira's clock has three nested units:

| Unit | Mainnet | Devnet | Events |
|---|---|---|---|
| **Block** | ≈ 2 s | ≈ 1 s | signer recording, evidence, validator messages, user transactions |
| **Checkpoint interval** (`FIN_INTERVAL`) | 300 blocks (≈ 10 min) | 30 | a checkpoint opens; the whole pool attests |
| **Epoch** (`EPOCH_LENGTH`) | 1,800 blocks (≈ 1 h) | 60 | rewards, downtime, activations and exits, random seed, committee change |

`EPOCH_LENGTH` is a multiple of `FIN_INTERVAL`, so every epoch contains a whole number of
checkpoints (6 on mainnet).

## One epoch, end to end

```mermaid
sequenceDiagram
  autonumber
  participant C as Committee (CometBFT)
  participant B as Bridge
  participant S as System contracts
  participant P as Validator pool
  loop every block
    C->>B: commit signatures and evidence of the previous block
    B->>S: recordSigners, applyEvidence
  end
  loop every FIN_INTERVAL blocks
    B->>S: openCheckpoint(h)
    P->>S: attestations (validator messages)
    S-->>S: checkpoint final at over 2/3 of the pool
  end
  P->>S: committee members commit and reveal randomness
  B->>S: onEpochEnd (last block of the epoch)
  S-->>B: next committee
  B->>C: validator updates
```

The following pages describe each of these steps in detail.
