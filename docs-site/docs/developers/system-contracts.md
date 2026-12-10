---
sidebar_position: 2
title: System contracts
---

# System contracts

Five contracts are predeployed at genesis as runtime code. They have no constructor, no proxy and
no owner. Calls marked **system** accept only `SYSTEM_CALLER` (`0xffff…fffe`, no key) or another
system contract.

| Contract | Address |
|---|---|
| STAKING | `0x0000000000000000000000000000000000001000` |
| COMMITTEE | `0x0000000000000000000000000000000000001001` |
| RANDOM | `0x0000000000000000000000000000000000001002` |
| FINALITY | `0x0000000000000000000000000000000000001003` |
| RESERVE | `0x0000000000000000000000000000000000001004` |
| ed25519 precompile | `0x0000000000000000000000000000000000000E25` |

## STAKING

### Operator functions

| Function | Notes |
|---|---|
| `register(bytes32 consPubKey, bytes pop, address duty, bytes dutyPop)` payable | exactly 100,000 NIRA; `dutyPop`: the duty key's signature over `dutyDigest(operator)`; see [Become a validator](../validators/become-a-validator) |
| `setDuty(address duty, bytes dutyPop)` | replace the node duty address (`dutyPop` from `nirad duty pop`) |
| `rotateKey(bytes32 newKey, bytes pop)` | unseated only, with a cooldown |
| `requestExit()` | Pending, Active or Jailed |
| `withdraw()` | after unbonding |
| `unjail()` payable | value = 100,000 − bond |

### Duty and system functions

| Function | Caller |
|---|---|
| `unjailByDuty()` | the duty address (zero-fee duty tx) |
| `markReady(uint64 id)` | FINALITY |
| `recordSigners(uint64, address[])`, `applyEvidence(address[])` | system |
| `genesisRegister`, `onEpochEndStake`, `setSeated` | COMMITTEE |
| `slash(uint64, uint32, uint8, bool)` | RANDOM, FINALITY |

### Views

| Function | Returns |
|---|---|
| `getValidator(uint64 id)` | `Validator` struct (below) |
| `getValidators(uint64 fromId, uint64 count)` | ids, structs, blocks signed this epoch (≤ 200) |
| `idOfOperator(address)` | validator id for an operator address |
| `idOfDuty(address)` | validator id for a current duty address |
| `idOfConsAddr(address)` | validator id for a CometBFT consensus address |
| `dutyOf(address signer, uint64 height)` | validator id a duty signature at `height` belongs to |
| `dutyDigest(address operator)` | what a duty key signs to serve `operator`: `keccak256("nira-duty-key-v1" ‖ chainId ‖ operator)` |
| `consAddr(bytes32 key)` | the CometBFT consensus address of a consensus key |
| `activeCount()`, `lastId()` | number of Active validators; highest id assigned |
| `readyLength(uint32)`, `readyAt(uint32, uint256)` | the ready list of a draw epoch |
| `signedIn(uint64, uint32)` | blocks a validator signed in an epoch |
| `queueLengths()` | activation and exit queue lengths |
| `drawable(uint64)`, `statusOf(uint64[])`, `keysOf(uint64[])` | draw eligibility, statuses, keys |

```solidity
enum Status { None, Pending, Active, Jailed, Exiting, Unbonding, Withdrawn, Tombstoned }
struct Validator {
    address operator; Status status; bool seated; bool tombstoned; uint32 activationEpoch;
    bytes32 consPubKey;
    uint96 bond; uint64 activeSince; uint32 jailedUntilEpoch; uint32 rotationEpochPlus1; uint32 readyEpoch;
    uint64 unbondEndHeight; uint32 signEpoch; uint32 signCount;
    address duty;
}
```

**Events:**
- `Registered(id, operator, consPubKey, activationEpoch)`
- `Activated(id)`
- `DutyChanged(id, duty)`
- `Ready(id, drawEpoch)`
- `ExitRequested(id, epoch)`
- `Unbonding(id, unbondEndHeight)`
- `Withdrawn(id, amount)`
- `KeyRotated(id, newKey)`
- `Jailed(id, untilEpoch)`
- `Unjailed(id)`
- `Slashed(id, kind, amount, tombstone)`, where kind is 0 DoubleSign, 1 DoubleAttest, 2 Downtime or 3 NoReveal

## COMMITTEE

| Function | Notes |
|---|---|
| `currentEpoch()` | the current epoch |
| `committeeSize()` | the number of seats filled |
| `getCommittee()` | ids and consensus keys of the seated members |
| `lastDraw()` | `(epoch, seed, added ids)` |
| `seatedEpoch(uint64)` | the epoch a member was seated |
| `onEpochEnd(uint64)`, `initGenesis(…)` | system |

**Events:** `CommitteeChanged(epoch, added, removed, deferred)`, `CommitteeUnderfilled(epoch, size, wanted)`.

## RANDOM

| Function | Notes |
|---|---|
| `commit(bytes32 c)` | from a seated validator's duty address |
| `reveal(bytes32 secret)` | from the duty address |
| `mix()` | the running mix |
| `hasCommitted(e, id)`, `commits(e, id)`, `revealed(e, id)` | per-validator state |
| `committerCount(e)`, `revealCount(e)` | per-epoch counts |
| `finalizeSeed(uint32)` | COMMITTEE |

**Events:** `Committed(id, epoch)`, `Revealed(id, epoch)`, `RandomnessDegraded(epoch)`.

## FINALITY

| Function | Notes |
|---|---|
| `attest(uint64 id, uint64 h, bytes32 blockHash, bytes sig)` | duty-key EIP-712 signature; anyone may relay |
| `reportDoubleAttest(id, h, hashA, sigA, hashB, sigB)` | anyone; `h` a past checkpoint height; slashes 100 % and tombstones |
| `checkpoint(uint64 h)` | `(hash, eligible, attestCount, isFinal, budget)` |
| `lastFinalized()` | `(height, hash)` |
| `lastFinal()` | height |
| `hasAttested(h, id)` | whether a validator attested a checkpoint |
| `digest(h, hash)`, `domainSeparator()` | EIP-712 helpers |
| `openCheckpoint(uint64)` | system |

The EIP-712 domain is `{name: "ChainCheckpoint", version: "1", chainId}` and the type is
`Attestation(uint64 height,bytes32 blockHash)`.

**Events:** `CheckpointOpened(height, hash, eligible, budget)`, `Attested(id, height)`,
`CheckpointFinalized(height, hash)`, `DoubleAttestSlashed(id, height)`.

## RESERVE

| Function | Notes |
|---|---|
| `claim(uint64 id)` | operator only; pays `accrued[id]` to the operator |
| `accrued(uint64)`, `accruedOf(uint64[])` | per-validator rewards |
| `totalAccrued()`, `freeReserve()` | reserve totals |
| `perCheckpoint()`, `attesterRemaining()` | attester budget |
| `settleEpoch`, `allocateCheckpoint`, `payAttester` | system contracts |

**Events:** `EpochSettled(epoch, release, cPot, aPot, paid)`, `Claimed(id, to, amount)`.

## Example: read a validator with cast

```bash
cast call 0x0000000000000000000000000000000000001000 'idOfOperator(address)(uint64)' 0xOperator --rpc-url $RPC
cast call 0x0000000000000000000000000000000000001001 'currentEpoch()(uint32)' --rpc-url $RPC
cast call 0x0000000000000000000000000000000000001003 'lastFinalized()(uint64,bytes32)' --rpc-url $RPC
```
