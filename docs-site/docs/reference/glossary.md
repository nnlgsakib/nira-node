---
sidebar_position: 3
title: Glossary
---

# Glossary

| Term | Meaning |
|---|---|
| **Active** | a bonded validator that can be drawn into the committee and must attest |
| **Attestation** | an EIP-712 signature by a validator's duty key over `(height, blockHash)` of a checkpoint |
| **Bridge** | `x/sysvalset`, the native module that calls system contracts and applies the committee to CometBFT |
| **Checkpoint** | a block every `FIN_INTERVAL` blocks that the whole pool attests |
| **Committee** | the seated validators that run CometBFT consensus (≤ `COMM_SIZE`) |
| **Consensus key** | the node's ed25519 key that signs blocks |
| **Duty key / duty address** | the node's secp256k1 key for zero-fee duties; holds no funds |
| **Duty tx** | a zero-fee system transaction carrying a validator duty |
| **Eligible** | Active validators counted when a checkpoint opens (the finality denominator) |
| **Epoch** | `EPOCH_LENGTH` blocks; the committee changes at each epoch end |
| **Final (checkpoint)** | attested by more than 2/3 of the eligible pool |
| **Jailed** | temporarily excluded after downtime or a missed reveal |
| **Operator** | the address that bonds, owns and controls a validator |
| **Pool** | all Active validators, seated or not |
| **Proof of possession (PoP)** | an ed25519 signature proving the registrant controls the consensus key |
| **Ready list** | validators eligible for the draw at the end of an epoch; closed one epoch ahead |
| **RESERVE** | the contract that holds the reward pool, fees and slashes |
| **Seated** | currently in the committee |
| **Seed** | the per-epoch randomness from commit-reveal, used to draw the committee |
| **SYSTEM_CALLER** | `0xffff…fffe`, the keyless sender of bridge system calls |
| **Tombstoned** | permanently banned after double-signing or double-attesting |
| **anira** | base unit: 10⁻¹⁸ NIRA |
