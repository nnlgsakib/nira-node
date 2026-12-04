---
sidebar_position: 2
title: Networks and wallet setup
---

# Networks and wallet setup

## Networks

| Network | Cosmos chain id | EVM chain id | Contract profile |
|---|---|---|---|
| Mainnet | `nira_9988990-1` | **9988990** | mainnet |
| Testnet | `nira_9988992-1` | **9988992** | mainnet |
| Devnet / localnet | `nira_9988991-1` | **9988991** | devnet (small committee, short epochs) |

A chain id has the form `nira_<evm chain id>-<revision>`. The node derives the EVM chain id from
it and refuses to start if `app.toml`'s `evm-chain-id` disagrees.

## Native coin

| | |
|---|---|
| Name / symbol | Nira / **NIRA** |
| Decimals | 18 |
| Base denom | `anira` (1 NIRA = 10¹⁸ anira) |
| Bech32 prefix | `nira` (Cosmos addresses; users normally see only `0x…` addresses) |

## Add the network to MetaMask

| Field | Localnet value |
|---|---|
| Network name | Nira Localnet |
| RPC URL | `http://localhost:8545` |
| Chain ID | `9988991` |
| Currency symbol | `NIRA` |

For testnet and mainnet, use the public RPC URL of your provider with chain id 9988992 or 9988990.

## Ports a node exposes

| Port | Service |
|---|---|
| 8545 | EVM JSON-RPC (HTTP), including the `nira_*` namespace |
| 8546 | EVM JSON-RPC (WebSocket) |
| 1317 | REST API, including `/nira/v1/*` |
| 26657 | CometBFT RPC |
| 26656 | CometBFT P2P |
| 26660 | Prometheus metrics |
