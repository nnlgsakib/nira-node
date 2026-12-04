---
sidebar_position: 1
slug: /intro
title: Introduction
---

# Nira Chain documentation

Nira Chain is a proof-of-stake blockchain with an Ethereum-compatible execution layer. It is built
on Cosmos SDK v0.54, CometBFT v0.39 and Cosmos EVM v0.7. The validator state machine (staking,
committee selection, randomness, checkpoint finality and rewards) is implemented as EVM system
contracts, which a native bridge module connects to CometBFT.

## Protocol summary

| Area | Design |
|---|---|
| Execution | EVM (Prague rules); Ethereum JSON-RPC; only Ethereum transactions are accepted |
| Consensus | CometBFT among a committee of at most 100 validators, each with voting power 1 |
| Validator admission | fixed bond of 100,000 NIRA; no delegation |
| Committee | partly re-drawn every epoch (1,800 blocks) from validators that proved liveness; ≤ 33 seats change per epoch |
| Randomness | per-epoch commit-reveal among committee members, XOR-combined |
| Finality | commit by the committee each block; checkpoint finality every 300 blocks, attested by more than 2/3 of all Active validators |
| Validator messages | attestations and randomness are delivered as fee-less, signature-authenticated messages processed by the node |
| Token | 510,000,000 NIRA, fixed; 30 % in a reward reserve, which also receives all fees and slashes |
| Governance | no admin keys or upgradeable contracts; changes require a chain upgrade |

| Network | Cosmos chain id | EVM chain id |
|---|---|---|
| Mainnet | `nira_9988990-1` | 9988990 |
| Testnet | `nira_9988992-1` | 9988992 |
| Devnet / localnet | `nira_9988991-1` | 9988991 |

## How these docs are organised

| Section | Audience | Contents |
|---|---|---|
| [Getting started](getting-started/quickstart-localnet) | everyone | run a local 10-node network; network endpoints |
| [How Nira works](how-it-works/overview) | everyone who needs to understand the protocol | the protocol from first principles, component by component |
| [Run a node](run-a-node/requirements) | node operators | requirements, installation, configuration |
| [Validators](validators/become-a-validator) | validator operators | registration, operations, monitoring |
| [Developers](developers/json-rpc) | dApp and tooling developers | JSON-RPC, system contract interfaces, precompiles |
| [API and monitoring](api/rest-api) | integrators, explorers, SREs | REST, `nira_*` RPC, metrics, logs |
| [Reference](reference/parameters) | everyone | parameters, CLI, glossary, FAQ |

If you are new to Nira, read [How Nira works](how-it-works/overview) in order. Each page builds on
the previous one.
