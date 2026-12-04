---
sidebar_position: 1
title: Parameters
---

# Parameters

All parameters are contract constants or genesis values. They change **only through chain
upgrades**.

## Per-network parameters

| Parameter | Mainnet / testnet | Devnet | Meaning |
|---|---|---|---|
| `COMM_SIZE` | 100 | 7 | committee seats |
| `ROTATION` | 25 | 2 | longest-seated members rotated out per epoch |
| `MAX_CHANGE` | 33 | 2 | max removals and max additions per epoch (< 1/3) |
| `MIN_SIZE` | 4 | 4 | the committee never shrinks below this |
| `MAX_DRAW_ATTEMPTS` | 200 | 28 | draws per epoch transition |
| `EPOCH_LENGTH` | 1,800 blocks (≈ 1 h) | 60 | blocks per epoch |
| `FIN_INTERVAL` | 300 blocks (≈ 10 min) | 30 | blocks between checkpoints |
| `UNBONDING_BLOCKS` | 907,200 (≈ 21 d) | 600 | bond lock after exit |
| `EVIDENCE_MAX_AGE` | 604,800 (≈ 14 d) | 300 | max evidence age (< unbonding) |
| `JAIL_EPOCHS` | 24 | 2 | jail length |
| `KEY_ROTATION_COOLDOWN` | 168 epochs | 2 | min epochs between consensus key rotations |
| Block time target | 2 s | 1 s `timeout_commit` | CometBFT |

## Fixed parameters

| Parameter | Value |
|---|---|
| Validator bond | 100,000 NIRA, exact |
| Voting power | 1 per seated validator |
| Downtime threshold | sign ≥ 50 % of recorded blocks in a fully seated epoch |
| Slash: double-sign / double-attest | 100 % + tombstone |
| Slash: missed reveal | 1 % + jail |
| Slash: downtime | 0 % + jail |
| Activations / exits per epoch | ≤ 100 each |
| Evidence per call | ≤ 16 |
| Finality quorum | `attestations × 3 > eligible × 2` |
| Reward release | 12,027 ppb of the free reserve per epoch |
| Committee / attester share | 70 % / 30 % |
| Duty txs per block | ≤ 256, ≤ ¼ of block bytes |
| Duty gas cap | 500,000 per duty |
| Duty expiry window | `validUntil ∈ [h, h+30]` |
| Duty pool size | 8,192 |
| Bridge gas caps | 3 M per block call, 30 M per epoch transition |
| Block gas limit | 30,000,000 |

## Supply

| | NIRA |
|---|---|
| Total (fixed) | 510,000,000 |
| Reserve at genesis | 153,000,000 |
| Admin at genesis (incl. genesis bonds) | 357,000,000 |
