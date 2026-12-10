# System contracts: pre-launch review

- Date: 2026-12-10. Scope: `contracts/src` (System, SystemStaking, SystemCommittee, SystemRandom,
  SystemFinality, SystemReserve) and their callers (`duty/`, `x/sysvalset`, explorer operator pages).
- Method: line-by-line review for each external entry point (who can call, what it trusts, what it
  pays or slashes), attack PoCs in Foundry (`contracts/test/Attack.t.sol`), then fixes with the PoCs
  kept as regression tests. Not a replacement for the external audit (readiness B1).

## Findings

| # | Severity | Finding | Status |
|---|---|---|---|
| F1 | High | **No duty-key proof of possession.** `register` and `setDuty` bound any address as a duty key. (a) Any validator could front-run a pending `register` with `setDuty(victimDuty)` for gas only, so the victim's registration reverted, and could repeat this on every retry (censors new validators). (b) `setDuty(X)` makes `X` unusable as an operator forever (`register` C2), so any address could be blocked for gas. | Fixed: `register(…, duty, dutyPop)`, `setDuty(duty, dutyPop)`; `dutyPop` = duty key's ECDSA signature over `keccak256("nira-duty-key-v1" ‖ chainId ‖ operator)`. PoCs A2, A3. |
| F2 | Low | **Evidence before binding** (external report). `dutyOf(signer, h)` had no lower bound, so signatures a key made before it was bound counted. Exploiting it needs the duty key's private key, and the key holder can produce valid evidence after binding anyway, so it adds no attacker. Fixed for exact semantics. | Fixed: `dutyBoundAt`; `dutyOf` counts heights from binding to retirement. PoC A1. |
| F3 | Low | **Evidence for any height.** `reportDoubleAttest` accepted future and non-checkpoint heights. Same precondition as F2 (the key). | Fixed: C0, `h` must be a past checkpoint height (`ErrNotCheckpoint`). PoC A1b. |
| F4 | Info | `register-tx --duty <addr>` (remote signer) must not derive the duty address from the proof: a proof for another operator recovers a random address, which would bind a key nobody holds. | `register-tx` takes `--duty` and `--duty-pop` and checks that they match. Go test `TestDutyPoP`. |

## Design risks (no code change; owner decision)

| # | Risk | Note |
|---|---|---|
| D1 | A leaked duty key can burn the whole bond: whoever holds it can sign two hashes for a checkpoint (100 % slash, tombstone). This applies within `EVIDENCE_MAX_AGE` after `setDuty` too, by design. | Honest nodes cannot double-attest by accident (one block per height, signer guard file). Options: keep 100 %, or lower the double-attest slash (e.g. 5–10 %) and accept a cheaper finality attack. Key custody: remote signer on a separate host. |
| D2 | Last-revealer bias in RAND (1 bit per withheld reveal, 1 % slash + jail). | Documented, randomness spec threat table; K4 monitoring. |
| D3 | `COMMITTEE.recover` walks every id ever registered. | Runs once at a recovery InitChain with 200 M gas; ids are bounded by bonds (≤ 5,100 at a time) and the 21-day unbonding, so years of churn stay far below the limit. |
| D4 | `attestedBits` is never pruned (one word per 256 validators per checkpoint). | One checkpoint every 300 blocks: ≈ 1.7 MB/year of slot data per 256 validators (≈ 34 MB/year at 5,100); acceptable, prune later if needed. |

## Checked, no issue

- Access control: every system hook is `onlySystem` or `onlyFrom(<contract>)`; `slash` only from RANDOM/FINALITY.
- Funds: STAKING balance = Σ bonds (withdraw and slash update state before the transfer, `nonReentrant`);
  RESERVE pays only from `freeReserve`; `claim` pays the operator only; slashed funds go to RESERVE.
- Signatures: OZ `tryRecover` rejects malleable and malformed signatures; attestation domain carries the
  chain id; duty, attestation, envelope (`nira-duty-v1`) and recovery (`nira-recovery-v1`) digests are distinct.
- Zero-fee duty txs: allowlist is `attest`, `commit`, `reveal`, `unjailByDuty` only (`duty/duty.go`).
- Epoch transition: all loops bounded (activations, exits, sweep, draw, settle); caps proved (Halmos, `Caps.t.sol`).
- Finality: attesters ⊆ validators Active at the snapshot, so `attestCount ≤ eligible`; pay per checkpoint ≤ budget.
- Evidence age (14 d) < unbonding (21 d): evidence cannot arrive after a withdrawal.

## Tests

`forge test`: 83 pass (Attack.t.sol 5 new). `go test ./duty/ ./x/... .` pass.
