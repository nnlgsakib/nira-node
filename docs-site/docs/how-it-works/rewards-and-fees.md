---
sidebar_position: 11
title: Rewards and fees
---

# Rewards and fees (RESERVE)

The supply is fixed at **510,000,000 NIRA**. There is no minting after genesis and no burning.
Validators are paid from a reserve that starts with 30 % of the supply and is refilled by
transaction fees and slashed bonds.

## Genesis allocation

| Holder | NIRA | Share |
|---|---|---|
| RESERVE contract (`0x…1004`) | 153,000,000 | 30 % |
| Admin address (includes the genesis validators' bonds) | 357,000,000 | 70 % |

## Flows

```mermaid
flowchart LR
  U["Users"] -->|"all tx fees<br/>(base + tip), every block"| R["RESERVE"]
  S["STAKING"] -->|"slashed bonds"| R
  R -->|"release: 12,027 ppb<br/>of free reserve per epoch"| P["Epoch release"]
  P -->|"70 %"| C["Committee pot<br/>by blocks signed"]
  P -->|"30 %"| A["Attester pot<br/>per checkpoint"]
  C --> Acc["accrued[id]"]
  A --> Acc
  Acc -->|"claim(id) by operator"| O["Operator"]
```

The **free reserve** is the RESERVE balance minus the rewards already credited but not yet
claimed (`totalAccrued`). Only the free reserve is ever released, so a credited reward is always
backed by funds.

## Epoch release

At each epoch end (step S1 of the transition):

```text
release = freeReserve × 12,027 / 10^9          (round down)
cPot    = release × 70 %                       (round down)
aPot    = release − cPot
```

12,027 ppb per hourly epoch compounds to about **10 % of the free reserve per year**. The reserve
decays geometrically and never reaches zero, and fees and slashes add to it. In year one, before
fees, about 15.3 million NIRA is released.

### Committee pot (70 %)

Split among everyone who signed blocks during the epoch, in proportion to the number of blocks
each signed:

```text
accrued[v] += cPot × signCount[v] / Σ signCount        (round down; the dust stays in the reserve)
```

A member that misses blocks earns less. A member rotated out at the end of the epoch is still paid
for that epoch, because settlement runs before membership changes.

### Attester pot (30 %)

Split equally across the next epoch's checkpoints (`EPOCH_LENGTH / FIN_INTERVAL` = 6 on mainnet).
For each checkpoint:

```text
budget per checkpoint = aPot / 6
pay per attestation   = budget / eligible
```

Every eligible validator that attests within the window receives the same amount, whether or not
it is seated. The attester pot is what pays validators that are not in the committee, and it is
the incentive to stay online between draws. Unattested shares stay in the reserve.

## Fees

Nira uses the EIP-1559 fee market (initial base fee 1 gwei, ±12.5 % per block). Unlike Ethereum,
**the base fee is not burned**:

1. the ante handler deducts the fee into the fee collector;
2. at the end of every block, the bridge moves the fee collector's whole balance to RESERVE;
3. fees join the free reserve and are released to validators over the following epochs.

Fees therefore reach validators gradually and in proportion to their work, not to whoever
proposed the block. The proposer has no fee incentive to reorder or censor transactions.

## Claiming

Rewards accumulate in `RESERVE.accrued[id]`. Only the validator's operator can claim them:

```solidity
RESERVE.claim(id)   // pays accrued[id] to msg.sender, which must be the operator
```

Claiming is a normal transaction and needs no epoch timing. Rewards do not expire, and they stay
claimable after exit.

## Supply invariant

At every height:

```text
Σ balances (including RESERVE and STAKING) = 510,000,000 NIRA
```

`/nira/v1/supply` reports total, reserve, bonded and circulating supply, and the localnet soak
runs check that the total stays exact.
