---
sidebar_position: 1
title: Requirements
---

# Requirements

## Hardware

| Role | CPU | RAM | Disk | Network |
|---|---|---|---|---|
| Validator | 8 cores | 32 GB | 1 TB NVMe | 100 Mbps symmetric, static IP or sentry setup |
| Full / RPC node | 8 cores | 32 GB | 1 TB+ NVMe (more for archive) | 100 Mbps |
| Localnet (10 nodes, one machine) | 4+ cores | 16 GB | 20 GB | — |

## Operating system

**Linux** (x86-64 or arm64), for example Debian 12 or Ubuntu 24.04. CometBFT's write-ahead log and
state files are unreliable on Windows file systems, so use Windows or macOS for development only.

## Software

| Tool | Version | Why |
|---|---|---|
| Go | 1.25+ | build `nirad` (cgo enabled: secp256k1) |
| C toolchain | gcc/clang | cgo |
| Docker | optional | container deployments |
| Foundry | optional | building contracts, `cast` for operator transactions |

## Network ports

| Port | Expose to | Purpose |
|---|---|---|
| 26656 | peers (public) | CometBFT P2P |
| 26657 | localhost / private | CometBFT RPC |
| 8545 / 8546 | public on RPC nodes only | EVM JSON-RPC HTTP / WS |
| 1317 | public on RPC nodes only | REST API |
| 26660 | monitoring network | Prometheus |

:::tip Validators
Keep 8545, 8546, 1317 and 26657 closed on validators. Serve users from separate RPC nodes.
:::
