---
sidebar_position: 9
title: Checkpoint finality
---

# Checkpoint finality (FINALITY)

A committed block is final for the **committee**: reverting it requires more than 1/3 of the
committee to sign conflicting blocks. The committee is a sample of at most 100 validators, so this
guarantee depends on that sample. Checkpoint finality adds a second guarantee that depends on the
**entire validator pool**.

## Two tiers of finality

| | Commit finality | Checkpoint finality |
|---|---|---|
| Signed by | the committee (≤ 100) | every Active validator |
| Frequency | every block | every `FIN_INTERVAL` blocks (300, ≈ 10 min) |
| Threshold | > 2/3 of committee power | > 2/3 of the Active pool |
| Latency | ≈ 2 s | ≈ 1 checkpoint interval plus attestation time |
| Revert requires | > 1/3 of the committee to equivocate | > 1/3 of the whole pool to sign two hashes for one height, which is provable and slashed 100 % |
| Read with | `eth_getBlockByNumber("latest" or "finalized")` | `nira_lastFinalized` |

Checkpoint finality runs alongside block production and never blocks it. If attestations stall,
blocks are still produced and checkpoints simply stay non-final.

## Lifecycle of a checkpoint

```mermaid
sequenceDiagram
  participant B as Bridge (BeginBlock h+1)
  participant F as FINALITY
  participant R as RESERVE
  participant N as Validator nodes
  B->>F: openCheckpoint(h)
  F->>R: allocateCheckpoint()
  F->>F: store hash, eligible = activeCount, budget
  N->>N: sign Attestation(h, hash) with duty key
  N-->>F: attest(id, h, hash, sig) as validator messages
  F->>R: payAttester(id, budget / eligible)
  F->>F: attestCount++, mark ready
  F-->>N: CheckpointFinalized once count × 3 > eligible × 2
```

### Opening

At block *h+1*, where *h* is a multiple of `FIN_INTERVAL`, the bridge calls
`openCheckpoint(h)`:

| Stored field | Value |
|---|---|
| `hash` | `blockhash(h)`, the CometBFT hash of block *h* |
| `eligible` | `STAKING.activeCount()` at that moment: the denominator, fixed for this checkpoint |
| `budget` | the attester reward for this checkpoint, from RESERVE |

The checkpoint from two intervals earlier is deleted unless it is the latest final one, so storage
stays constant.

### Attesting

The message is EIP-712 typed data:

```text
domain  = { name: "ChainCheckpoint", version: "1", chainId }
type    = Attestation(uint64 height, bytes32 blockHash)
```

`attest(id, h, blockHash, sig)` checks, in order:

| Check | Rule | Error |
|---|---|---|
| C1 | the checkpoint exists, and `block.number ≤ h + FIN_INTERVAL` | `ErrWindowClosed` |
| C2 | the recovered signer equals the validator's **current duty address** | `ErrBadSig` |
| C3 | the validator is Active, and `activeSince ≤ h` | `ErrNotEligible` |
| C4 | it has not attested this checkpoint yet (one bit per validator) | `ErrAlreadyAttested` |
| C5 | `blockHash` equals the stored hash | `ErrWrongHash` |

C3 guarantees `attestCount ≤ eligible`, because only validators that were Active when the
checkpoint opened can count. C5 means an attestation for another fork is never a vote. It can
only serve as evidence.

On success:
1. the attester is paid `budget / eligible`;
2. it is marked ready for the next draw;
3. once `attestCount × 3 > eligible × 2`, the checkpoint becomes final and `lastFinal` advances.

Attestations that arrive after finality, within the window, still count and are still paid.

### Delivery

Nodes do not send attestations as user transactions. Each node's duty runner signs an attestation
for every open checkpoint it has not attested, and gossips it as a zero-fee
[validator message](validator-messages). Any proposer includes it, and the contract call runs in
BeginBlock. The contract does not depend on how the call arrives: anyone may relay a valid
signature through an ordinary transaction as well.

## Safety argument

Suppose two different hashes A and B are both final at height *h*. Each has more than 2/3 of
`eligible` attestations, so more than 1/3 of the eligible validators signed both. Each such pair of
signatures is a **double attestation**:

```text
reportDoubleAttest(id, h, hashA, sigA, hashB, sigB)
```

Anyone may submit it within `EVIDENCE_MAX_AGE`, for a checkpoint height that has passed. The signer is resolved with
`STAKING.dutyOf(signer, h)`: a duty key answers for the heights from its binding to its retirement, so one retired after height *h* is still attributable and signatures made before binding never count. The
penalty is a **100 % slash and tombstoning**.

Breaking checkpoint finality therefore costs more than 1/3 of all bonds (on mainnet with *N*
validators, more than N/3 × 100,000 NIRA), regardless of which validators held committee seats.

## Recommendations for integrators

| Value at risk | Wait for |
|---|---|
| Ordinary transfers, DeFi | commit (≈ 2 s) |
| Exchange deposits, bridges, large settlements | `nira_lastFinalized.height ≥ tx block height` |

## Known limits

- **Inactive pool members dilute the quorum until jailed.** An Active validator that stops
  attesting counts in `eligible` for up to two epochs; then the
  [inactivity rule](slashing-and-jailing#fault-table) jails it. If more than 1/3 of the pool goes
  silent at once, checkpoints stop finalizing (blocks continue), and the rule does not fire,
  because it requires a finalized checkpoint in the window.
- **Halt recovery.** If more than 1/3 of the committee is offline, block production halts (see
  [Consensus](consensus)). Operators export the state at the halt height H, sign it with their
  duty keys, and restart at H+2 with a committee drawn only from the signers. The restart needs
  signatures from more than 2/3 of the Active pool; every node checks them at start. See the
  [recovery runbook](../validators/halt-recovery).
