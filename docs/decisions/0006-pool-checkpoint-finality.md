# ADR-0006: Whole-pool checkpoint finality on top of the committee

- Status: accepted (2026-12-04, amended same day during spec — see Amendments)
- Date: 2026-12-04
- Written by: design-protocol
- Related: ADR-0003, R-F4, R-N7, R-N8, T1, T3, K1, K2

## Context
The user wants no security tradeoff from the slot mechanism, while keeping fixed bond, equal power, no delegation and an unlimited pool. In ADR-0003 alone, safety depends on the attacker's share of the 100-seat committee, so an attacker with ~20% of the pool will eventually win ≥ 1/3 of a committee by luck. That weakness comes from sampling: only 100 validators' signatures decide finality.

The fix is to have the whole pool sign finality, without making every pool member a BFT participant in every block. Ethereum uses the same split: a small group produces blocks, all validators finalise checkpoints.

## Options considered
| Option | Pros | Cons |
|---|---|---|
| A. Committee only (ADR-0003) | Simple | Safety threshold ~15% of pool instead of 33% |
| B. Bigger committee (150–200) | No new mechanism | Only shifts the threshold (~17–18%); slower blocks |
| C. **Committee makes blocks + whole pool attests checkpoints** | Safety threshold back to 1/3 of **all** bonds; fixed BFT cost; unlimited pool | Two finality levels; more contract and node logic |
| D. Committee + BLS-aggregated pool votes in consensus | Same as C, one finality level | New crypto and consensus changes; far more complex |

## Decision
Option C, built simply:
1. **Fast finality (2 s):** the random committee of 100 finalises each block with BFT (ADR-0003, unchanged).
2. **Full finality (≈ 10 min):** every `P-FIN-interval` = 300 blocks is a checkpoint. Every pool member's node sends one `attest(checkpointHeight, blockHash)` tx, signed by the validator's own account key. Plain EVM txs, no new cryptography.
3. When attesters holding > 2/3 of pool bonds agree on the same hash, the checkpoint is **pool-final**. RPC exposes it as the Ethereum `finalized` block tag. Exchanges and bridges use `finalized`.
4. **Slashing:** attesting two different hashes for the same checkpoint = slash 100% + ban (anyone can submit both signed messages as proof). Missing attestations: no reward for that checkpoint (no slash).
5. **Halt recovery without an admin:** if the committee stops producing blocks, pool members sign an off-chain message naming a fresh committee drawn from the last pool-final state. Node software restarts with that committee only if the message carries > 2/3 of pool bonds. Committee members who did not sign during the halt are slashed in the recovery state. No team key involved.
6. Attestation txs are fee-free but limited to 1 per pool member per checkpoint, so they cannot be used for spam.

## Consequences
- Safety of full finality = > 1/3 of **all pool bonds** must sign two conflicting checkpoints, which is fully slashable. Same threshold as a normal PoS chain where everyone validates.
- A captured committee can at most delay blocks or break fast finality. Breaking fast finality is still slashable (double-sign evidence), and pool finality refuses to confirm the bad fork.
- Halting attacks cost the attacker their seats and rewards (recovery jails the stuck committee); they cannot fork full finality. (Amended: jail, not slash — see Amendments.)
- Block space: pool of 10,000 means ~33 attest txs per block (≈ 15% of R-N5 capacity). Revisit when the pool exceeds 5,000: switch to BLS aggregation (Option D style, one tx per checkpoint).
- New components: checkpoint-attestation contract, `finalized` tag in RPC, recovery tool in node software.

## Amendments (2026-12-04, design-spec)
- **Point 5 corrected:** committee members who stop signing during a halt are **jailed, not slashed**. Not signing cannot be proven on-chain, and slashing without verifiable evidence is unsafe (honest-but-offline members would lose bonds). The recovery removes and jails the whole stuck committee.
- **Point 6 dropped:** attestations pay normal gas instead of a fee-free tx class (no custom mempool rule, no spam vector). Fees return to the reserve anyway (ADR-0007).
- Attestations are EIP-712 signatures by the operator key, relayable by anyone, so conflicting signatures from different forks are directly usable as slashing evidence.
- With 357 M circulating coin the pool cannot exceed 3,570 validators (ADR-0007), so per-validator attest txs always suffice.

## Revisit when
Pool > 5,000 validators (aggregate signatures), or benchmarks show attestation load above 10% of block gas.
