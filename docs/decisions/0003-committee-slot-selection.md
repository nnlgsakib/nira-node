# ADR-0003: Unlimited pool, random committee with partial rotation

- Status: accepted (2026-12-04)
- Date: 2026-12-04
- Written by: design-protocol
- Related: R-F4, R-N2, R-N7, T1–T4, K1, K2, K4, ADR-0006 (removes the sampling security weakness)

## Context
The user wants unlimited validators but without BFT cost growing (BFT message cost ~n², block time degrades past ~100–150 validators). Proposed: a slot mechanism that picks a fixed-size committee from an unlimited pool.

Key fact: with a committee, safety and liveness depend on the attacker's share **of the committee**, not of the whole pool. Random sampling gives an attacker a chance to get lucky.

Probability an attacker holding share p of pool bonds wins ≥ 1/3 of seats (binomial):

| Committee | p = 10% | p = 15% | p = 20% | p = 25% |
|---|---|---|---|---|
| 100 seats, per draw | 7e-11 | 1.8e-6 | 7.4e-4 | 2.8e-2 |
| 100 seats, per year (hourly) | ~0 | 1.6% | ~100% | ~100% |
| 150 seats, per year (hourly) | ~0 | ~0 | 31% | ~100% |
| 200 seats, per year (hourly) | ~0 | ~0 | 4.6% | ~100% |

(Partial rotation makes draws correlated, so real per-year numbers are lower than the hourly row; treat it as an upper bound.)

Comparison with a capped set: with cap 100 + waitlist, an attacker needs 34 bonds and patience. With a random committee and a pool of 1,000, the attacker needs ~150 bonds (15%) to get a meaningful chance. **Once the pool is larger than ~230 validators, slots cost the attacker more than a cap does.** With a small pool (≤ 100) every validator is in the committee — identical to normal BFT.

## Options considered
| Option | Pros | Cons |
|---|---|---|
| No cap | Truly everyone validates | Block time collapses as pool grows; unreliable |
| Cap 100 + FIFO waitlist | Simple, no randomness | Incumbents never leave; attacker needs only 34 bonds; waitlist can be years |
| Random committee, full reshuffle each epoch | Unlimited pool, fixed BFT cost | Whole committee can be offline at once ⇒ halt; many draws per year ⇒ more capture chances |
| **Random committee, partial rotation + readiness check** | Unlimited pool, fixed BFT cost; at most 25% of seats change per epoch so a bad draw cannot halt alone; only nodes that proved they are online get seated | Needs randomness beacon; extra contract logic |

## Decision
Random committee, partial rotation:
- `P-COMM-size` = 100 (bounds 50–150), `P-COMM-rotation` = 25 seats/epoch, `P-EPOCH-length` = 1,800 blocks.
- Draw uniformly without replacement (equal bonds ⇒ equal chance) from pool members that are eligible and submitted a readiness tx in the previous epoch.
- Seed from commit-reveal among committee members, one-epoch lookahead; missing reveal is penalised.
- Rewards go only to the committee ⇒ expected yield per pool member = size / pool. As the pool grows, yield per validator drops, so the pool self-limits economically.
- Explicit trust bound T3: attacker < 15% of pool bonds.

## Consequences
- BFT cost fixed at 100 regardless of pool size.
- New validators wait a random time to be seated (pool 1,000 ⇒ ~2.5% chance per epoch per member).
- Security depends on pool concentration; monitoring of top operators' share is required.
- Liveness attack (≥ 1/3 seats refuse to sign) halts the chain; recovery is social (K2).
- Follow-up: protocol-randomness (Q7), protocol-staking-validators (selection algorithm O(rotation) gas, readiness, penalties).

## Revisit when
Pool concentration of one operator exceeds 10%, or benchmarks show 150 seats fit within 2 s blocks (then raise P-COMM-size).
