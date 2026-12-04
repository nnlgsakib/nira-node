# ADR-0007: Fixed supply, reserve-funded rewards, fees recycled to reserve

- Status: accepted (allocation and supply given by user; release rate, split and fee routing proposed by design-spec)
- Date: 2026-12-04
- Written by: design-spec (protocol-tokenomics)
- Related: TOKEN spec, INV-TOKEN-1..5, K9, K10, Q11

## Context
User: total supply 510 M, no inflation and no deflation, 100,000 coin bond, 30% in a reward reserve contract, 70% to the admin wallet. No inflation ⇒ rewards must come from the reserve; no deflation ⇒ nothing may be burned (EIP-1559 base fee burn and slash burn are both excluded).

## Options considered
| Option | Pros | Cons |
|---|---|---|
| Linear release (15.3 M/yr for 10 yr) | Predictable | Cliff to zero in year 10; security budget then fees only |
| **Geometric release (10%/yr of free reserve) + fees and slashes refill the reserve** | Never empties; adapts to fee income; no mint/burn | Rewards decline over time unless fees grow |
| Fees to proposer | Standard | Extra incentive games; reserve not refilled |

## Decision
- Genesis: RESERVE 153,000,000; admin wallet 357,000,000 (genesis validator bonds come from this).
- Per epoch release = free reserve × 12,027 ppb (≈ 10%/yr). Split 70% committee (by blocks signed) / 30% attesters (per checkpoint).
- All fees (base + priority) and all slashed funds go to RESERVE. Total supply constant forever (INV-TOKEN-1).

## Consequences
- Year-1 rewards ≈ 15.3 M coin. Yield per validator ≈ 15.3 M / (pool × 100k): ~31% at 500 validators, ~7.6% at 2,000.
- Max possible pool: only 357 M coin circulate ⇒ ≤ 3,570 bonds ⇒ attestation load ≤ 12 tx/block; BLS aggregation (ADR-0006 revisit) is never needed under this supply.
- **Admin wallet holds 70% of supply and up to 100% of bondable coin at launch.** It can, by bonding, control both the committee and full finality. Security = admin honesty until distribution (K9).
- No proposer tip incentive; tx ordering still by priority fee in the mempool.

## Revisit when
Fee income > 50% of release (consider lowering release), or admin share of bonds > 1/3 at any time after launch.
