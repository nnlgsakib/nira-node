---
sidebar_position: 10
title: Validator messages
---

# Validator messages (duty transactions)

Validators must regularly submit signed protocol messages:

- checkpoint attestations, every `FIN_INTERVAL` blocks;
- randomness commits and reveals, every epoch;
- an unjail request after a downtime jail.

The code and CLI call these **duties**. This page describes how a duty gets from the node into
state.

## Why they are not ordinary transactions

Submitting duties as ordinary EVM transactions would require a funded hot wallet on every node.
Duties would then compete with users for block space and depend on gas prices, so a fee spike
could delay finality. BNB Smart Chain, Ronin and Celo deliver consensus messages through a
separate path inside the node, and Nira does the same:

| Property | Ordinary EVM tx | Duty |
|---|---|---|
| Fee | gas × price | none |
| Nonce | per account, strictly ordered | none: deduplicated by content and expiry |
| Sender funds | required | none; the duty address holds no balance |
| Block space | competes with users | reserved: ≤ 256 per block and ≤ ¼ of block bytes, placed first |
| Allowed calls | any | four system functions only |
| Visible as EVM tx | yes | no: effects appear as contract events |

## Duty key

Each node has a secp256k1 **duty key** in `config/duty_key.json` (mode 0600), created by
`nirad duty address` or on first start. Its address is registered in STAKING as the validator's
`duty`. The duty key:

- holds no funds and cannot move the bond or the rewards;
- can only call the four allowed functions;
- can be replaced at any time by the operator with `setDuty`.

A stolen duty key lets the thief do the validator's duties, or sign double attestations in the
validator's name. Treat it with the same care as the consensus key.

## Wire format

A duty is carried in the block as a raw transaction with a distinctive prefix, which no Cosmos or
Ethereum transaction encoding starts with:

```text
"\x00NIRADT1" | validUntil (8 bytes, big-endian) | to (20) | signature (65: r ‖ s ‖ v, v ∈ {0,1}) | calldata
```

The signature is secp256k1 over:

```text
digest = keccak256("nira-duty-v1" ‖ chainId (32 bytes) ‖ validUntil (8) ‖ to (20) ‖ calldata)
```

| Rule | Value |
|---|---|
| Allowed targets and functions | `FINALITY.attest`, `RANDOM.commit`, `RANDOM.reveal`, `STAKING.unjailByDuty` |
| Max calldata | 512 bytes |
| Signature | low-s only (no malleability) |
| Expiry | valid in block *h* iff `h ≤ validUntil ≤ h + 30` |
| Identity (for deduplication) | `keccak(signer ‖ to ‖ calldata)` |

## Path through the node

```mermaid
flowchart LR
  R["Duty runner<br/>(after each commit)"] -->|sign| P["Duty pool<br/>≤ 8,192 entries"]
  G["P2P gossip"] --> C["CheckTx<br/>parse + simulate"]
  C --> P
  P -->|"PrepareProposal<br/>≤ 256, first"| B["Block"]
  B -->|"ProcessProposal<br/>stateless checks"| V["Committee vote"]
  V -->|"BeginBlock"| E["EVM call from<br/>duty address, no fee"]
```

1. **Runner.** After every commit the node reads its own validator record and decides what is due:
   - an attestation for each open checkpoint it has not attested;
   - a commit if it is seated and has not committed for the next epoch;
   - a reveal if it has an unrevealed commit for the current epoch;
   - `unjailByDuty` if its jail has ended and its bond is full.

   It signs each one with `validUntil = h + 15`.
2. **Admission.** A duty received locally or from a peer is parsed, and its signature is
   recovered. The call is then **simulated** against the latest state. Duties that would revert,
   such as an attestation from a non-validator, never enter the pool, and they are not gossiped.
   Duplicates and expired duties are dropped.
3. **Proposal.** The proposer puts live duties at the front of the block: up to 256, using at most
   a quarter of the block's bytes. EVM transactions fill the rest.
4. **Validation.** Every committee member checks the block's duties **statelessly** in
   ProcessProposal:
   - each is well-formed, correctly signed and live at *h*;
   - there are no duplicates;
   - there are no more than 256.

   A block that breaks any rule is rejected. No state is read, so this check cannot diverge
   between nodes.
5. **Execution.** In BeginBlock, after signer recording, evidence and checkpoint opening, the
   bridge runs each duty:
   - it confirms that the signer is a current duty address (`STAKING.idOfDuty`);
   - it executes the call as an EVM call **from the duty address**, with a 500,000 gas cap and
     no fee, in its own cache context.

   A reverted duty changes nothing. It is counted in `nira_duties_total{result="failed"}`.
6. **Results.** Duties have no EVM receipt. In the block results their entry reads
   `validator duty`, and their effects are the contract events (`Attested`, `Committed`,
   `Revealed`, `Ready`, `Unjailed`).

## Abuse resistance

| Concern | Why it is bounded |
|---|---|
| Free spam from non-validators | admission simulates the call; only a registered duty address passes, and only for a call that succeeds |
| Replay | contract state makes every duty one-shot (one attestation per checkpoint, one commit or reveal per epoch); expiry limits how long a duty can circulate |
| Cross-chain replay | the chain id is part of the signed digest |
| Block-space exhaustion | hard limits of 256 duties and ¼ of block bytes, checked by every committee member |
| A proposer that includes bad duties | ProcessProposal rejects the block |
| A proposer that censors duties | proposers rotate every block, and the attestation window is a full `FIN_INTERVAL` |
| Gas | each duty is capped at 500,000 gas, and the count is capped |
