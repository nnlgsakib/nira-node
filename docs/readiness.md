# Production readiness — Nira Chain

- Assessed: 2026-12-04, commit after `8c56892` (pre-testnet checks)
- Verdict: **not ready for mainnet.** Code-side work is complete and tested on a single-host localnet. Four blockers
  need people or infrastructure: external audit, multi-host testnet, genesis ceremony, admin-allocation plan.

## Blocking

| # | Item | Status | Owner |
|---|---|---|---|
| B1 | External audit: system contracts, `x/sysvalset`, `duty/`, `nirad recovery`, ed25519 precompile | not started; audit package below | team + auditor |
| B2 | Testnet `nira_9988992-1` on ≥ 4 Linux hosts in ≥ 2 regions, sentry nodes, ≥ 2 weeks with an upgrade fork and a recovery drill | not started (localnet only; Windows hosts ruled out, K14) | ops |
| B3 | Genesis ceremony: genesis validator set (Q9), published genesis hash, operators confirm keys | not started | ops-launch |
| B4 | Admin wallet holds 70 % of supply (K9/K10): published address and distribution plan; key on a hardware wallet | user decision | user |

## Requirements evidence

| Req | Target | Evidence | Status |
|---|---|---|---|
| R-F1–F3 register, fixed bond, no delegation | contract rules | `Staking.t.sol`; localnet registrations | met |
| R-F4 random committee | commit–reveal seed, partial Fisher–Yates | `Committee.t.sol` (χ² uniformity), Halmos `check_caps`/`check_uniform` | met |
| R-F5 exit + 21 d unbonding | contract rules | `Staking.t.sol` | met (not exercised on a long-running net) |
| R-F6 double-sign slash, downtime jail | 100 % + tombstone; jail | localnet chaos: real `DuplicateVoteEvidence` ⇒ tombstone; double attest ⇒ tombstone | met |
| R-F7 rewards from reserve | 70/30 split | `Finality.t.sol` (ReserveTest), devnet accrual check | met |
| R-F9 fixed supply 510 M | invariant | every localnet run ends at exactly 510,000,000 NIRA; `Invariant.t.sol` | met |
| R-N1 block time ≤ 2 s p95 | 2 s | mainnet-profile soak on one Docker Desktop host, 3 h at 100 tx/s with restarts: 2.34 s average, inclusion p95 3.2 s (localnet.md); needs Linux hosts with separate machines (B2) | not met on one shared host; unverified on real hosts |
| R-N2 100 seats, epoch ≤ 30 M gas | 30 M | `Scale.t.sol`: worst case 11.7 M (cold storage); `recordSigners` 0.8 M of 3 M | met |
| R-N5 ≥ 200 native/s, ≥ 50 ERC-20/s | throughput | loadtest: 500/s native all included (devnet); 80 ERC-20/s + 100 native/s (mainnet profile) | met on one host |
| R-N6 state sync < 1 h | sync time | fresh node restored a snapshot and caught up in 26 s (localnet, small state) | met; recheck with mainnet-size state (B2) |
| R-N7 pool finality | > 1/3 pool to break | design (ADR-0006); double attest slashable (chaos run) | met by design |
| R-N8 full finality ≤ 10 min | 300-block interval | checkpoints final within one interval on every run | met on localnet |

## Safety and liveness checks done

| Check | Evidence |
|---|---|
| Partitions: minority cut ⇒ majority continues, heals with identical hashes; 3/7 cut ⇒ halt, no fork, self-heals | localnet.md §Chaos run |
| Halt recovery with > 2/3 pool signatures; ≤ 2/3 or tampered state refused | localnet.md §Gap-closing run |
| Mid-epoch eviction; automatic recovery (lock, no quorum ⇒ wait, quorum ⇒ restart, late nodes join, unlock when the halted chain resumes) | localnet.md §Halt tolerance run |
| Halt recovery with Blockscout attached: contiguous blocks (gap block at H+1), block time never goes back, no indexer errors | localnet.md §Halt recovery with an explorer attached |
| Four recoveries on one network; late join without the halt timeout; reconnect storm bounded | localnet.md §Repeated recoveries and late join |
| Restart from export | localnet.md §Gap-closing run |
| Inactivity jail + duty unjail | localnet.md §Gap-closing run |
| Double-attest guard in the signer, remote signer authentication | `duty/signer_test.go` |
| Duty spam: per-signer and per-block caps | `duty/adversarial_test.go` |
| Fork schedule validation | `app/upgrades_test.go` |
| Static analysis | Slither re-run, Aderyn 0.6.8, forge lint — all findings triaged, no open item; Halmos proofs of the committee caps — contracts-report.md |
| Soak: devnet 2 h 16 m / 112 epochs; mainnet profile 3 h 4 m, 1.08 M tx, 9 restarts, 0 rejected, supply exact | localnet.md |

## Not blocking, before mainnet

| Item | Note |
|---|---|
| HSM/KMS backend for the duty signer | remote signer works with a key file on a separate host |
| Duty guard window | keeps 128 checkpoint heights (≈ 21 h on mainnet: 300 blocks × 2 s each); a node restored from an older backup must not reuse an older guard file |
| Q4 bridges/IBC | assumed none at launch |
| Q16 adapter notes for cosmos/evm v0.7.4 | documentation only |
| Monitoring and alerting | metrics exist (docs-site API → metrics); alert rules to be written with the testnet |
| Runbooks | upgrades, halt recovery, remote signer on the docs site; test the recovery drill on the testnet |
| Residual: eviction on a small pool | with pool ≈ committee a live unseated replacement is rare; the member then stays and the epoch-end downtime rule applies |
| Residual: recovery needs a supervisor | the node exits twice; without a restart policy it stays down (documented, halt-recovery page) |
| Residual: declined node | a node whose last precommit is above H does not vote; operators decide (rare: needs a commit-or-not split at H+1) |
| Residual: late quorum after recovery | closed: restart spread 0.25–0.47 s with re-gossip + 5 s linger, no running validator slashed; a late node joins within ≈ 20 s (early join); the reveal window after a recovery is ≥ 1,798 blocks (≈ 1 h) on mainnet, so only a node offline for longer loses 1 %, as for any downtime (localnet.md §Repeated recoveries) |
| Residual: Byzantine double participation | a validator that signs a recovery vote and also keeps signing the halted chain breaks the lock assumption; needs ≥ 1/3 of that committee Byzantine, outside T2 |

## Audit package

Frozen commit; specs `docs/spec/*` (staking 0.5, committee 0.4, bridge 0.3, finality 0.6); invariants `docs/spec/invariants.md`;
threat model `docs-site/docs/how-it-works/security-model.md`; `docs/contracts-report.md` (tests, gas, static analysis,
deviations); `docs/deployments/localnet.md` (on-chain runs); ADR-0001–0013.
