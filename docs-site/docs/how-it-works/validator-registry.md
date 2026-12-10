---
sidebar_position: 5
title: Validator registry
---

# Validator registry (STAKING)

STAKING (`0x…1000`) holds every validator's record and bond, and it is the only contract that
changes a validator's status.

## The validator record

| Field | Type | Meaning |
|---|---|---|
| `operator` | address | the account that registered the validator; it owns it and controls it |
| `consPubKey` | bytes32 | ed25519 consensus key, used by CometBFT to sign blocks |
| `duty` | address | secp256k1 address of the node's duty key, used to sign attestations and randomness (see [Validator messages](validator-messages)) |
| `bond` | uint96 | locked NIRA; 100,000 unless slashed |
| `status` | enum | see the state machine below |
| `seated` | bool | currently a committee member |
| `tombstoned` | bool | permanently banned |
| `activationEpoch` | uint32 | epoch from which the validator becomes Active |
| `activeSince` | uint64 | height at which it last became Active; checkpoint eligibility starts here |
| `jailedUntilEpoch` | uint32 | earliest epoch for unjailing |
| `unbondEndHeight` | uint64 | earliest height for `withdraw` |
| `readyEpoch` | uint32 | draw epoch the validator last qualified for |
| `signEpoch`, `signCount` | uint32 | blocks signed in the current epoch |

Validators are numbered from 1 in registration order. Each validator id has three keys, with
separate roles:

| Key | Algorithm | Where it lives | Signs | Replaceable |
|---|---|---|---|---|
| Operator | secp256k1 | operator's wallet (cold or hardware) | register, exit, withdraw, claim, unjail, key changes | no; it *is* the validator's identity |
| Consensus | ed25519 | node (`priv_validator_key.json`) | blocks and votes | yes, with `rotateKey`, only while not seated |
| Duty | secp256k1 | node (`duty_key.json`) | attestations, randomness commits and reveals, unjail after downtime | yes, with `setDuty`, at any time |

## Lifecycle

```mermaid
stateDiagram-v2
  [*] --> Pending: register (100,000 NIRA)
  Pending --> Active: epoch end
  Active --> Jailed: downtime, missed reveal
  Jailed --> Active: unjail after JAIL_EPOCHS, bond full
  Pending --> Exiting: requestExit
  Active --> Exiting: requestExit
  Jailed --> Exiting: requestExit
  Exiting --> Unbonding: epoch end, once not seated
  Unbonding --> Withdrawn: withdraw after UNBONDING_BLOCKS
  Active --> Tombstoned: double-sign, double-attest
  Jailed --> Tombstoned: evidence
  Exiting --> Tombstoned: evidence
  Unbonding --> Tombstoned: evidence
  Tombstoned --> Unbonding: remaining bond released
```

| Status | Counts toward the finality pool | Can be drawn | Must attest |
|---|---|---|---|
| Pending | no | no | no |
| Active | yes | yes, once ready | yes |
| Jailed | no | no | no |
| Exiting | no | no | no; stays seated until the committee removes it |
| Unbonding | no | no | no |
| Withdrawn / Tombstoned | no | no | no |

## Registration

`register(consPubKey, pop, duty, dutyPop)` with `msg.value` of exactly 100,000 NIRA:

| Check | Rule |
|---|---|
| C1 | value equals the bond |
| C2 | caller is not already an operator, and is not anyone's duty address |
| C3 | `consPubKey` is a valid ed25519 point |
| C4 | the consensus key has never been used, by anyone, at any time |
| C5 | `pop` is an ed25519 signature by `consPubKey` over `"REGISTER" ‖ chainId ‖ caller`, checked by the [ed25519 precompile](../developers/ed25519-precompile) |
| C6 | `dutyPop` is a signature by the `duty` key over `keccak256("nira-duty-key-v1" ‖ chainId ‖ caller)` |
| C7 | `duty` is non-zero, differs from the caller, and is not an existing duty or operator address |

The proofs of possession (C5, C6) prevent someone from registering a consensus key or a duty key they do not hold: a front-runner cannot take a pending registration's keys, and nobody can block an address by binding it as their duty.
Without it, an attacker could claim an honest validator's key and attribute that validator's
signatures, or slashable evidence, to itself.

The validator becomes Pending, with `activationEpoch = currentEpoch + 1`, and turns Active at the
next epoch end. At most 100 activations are processed per epoch. The rest wait in a queue.

## Readiness

An Active validator is not automatically eligible for the committee. It joins the **ready list**
for the next draw by proving it is online: its first accepted checkpoint attestation in an epoch
calls `STAKING.markReady(id)`, which appends it to `readyList[currentEpoch + 1]`.

| Property | Reason |
|---|---|
| Readiness is earned by attesting, not by a separate signal | being ready costs no extra transaction, and only nodes that actually run can be drawn |
| The list for epoch *e*'s draw closes at the end of epoch *e−1* | no validator can decide to enter after the seed for the draw is known (see [Random beacon](random-beacon)) |
| Seated members are not added | they are already in the committee |

## Exit and unbonding

1. `requestExit()`: status becomes Exiting, and the validator leaves the finality pool.
2. If it is seated, the committee removes it at the next epoch end, as a forced removal subject to
   `MAX_CHANGE`.
3. At the first epoch end at which it is not seated, it becomes Unbonding with
   `unbondEndHeight = height + UNBONDING_BLOCKS` (≈ 21 days on mainnet).
4. `withdraw()` pays the remaining bond to the operator.

The unbonding period is longer than the evidence window (`EVIDENCE_MAX_AGE`, ≈ 14 days), so a
validator cannot withdraw before its last slashable act becomes provable.

## Key changes

| Operation | Constraints | Effect on past liability |
|---|---|---|
| `rotateKey(newKey, pop)` | Pending or Active, not seated, once per `KEY_ROTATION_COOLDOWN` epochs, new key unused, PoP over `"ROTATE" ‖ chainId ‖ operator` | the old key stays mapped to the validator, so double-sign evidence on it still slashes |
| `setDuty(duty, dutyPop)` | not withdrawn or tombstoned; same rules as registration C6 and C7 | the old duty address is recorded with its retirement height, so `dutyOf(signer, h)` still attributes double attestations at earlier heights |
