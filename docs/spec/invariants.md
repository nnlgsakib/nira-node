# Invariants

Test / Model columns are filled by quality-testing / quality-formal-verification.

| ID | Component | Statement (short) | Severity | Test | Model | Spec |
|---|---|---|---|---|---|---|
| INV-STAKE-1 | STAKE | balance(STAKING) == Σ non-withdrawn bonds | critical | InvariantTest.invariant_STAKE_accounting | | staking.md |
| INV-STAKE-2 | STAKE | Pending/Active validators hold exactly P-STAKE-bond | high | InvariantTest.invariant_STAKE_accounting | | staking.md |
| INV-STAKE-3 | STAKE | consensus keys unique forever; never reused | critical | StakingTest.test_register_C4_keyUsed, test_rotateKey_checks | | staking.md |
| INV-STAKE-4 | STAKE | Tombstoned never returns | critical | InvariantTest.invariant_STAKE_accounting | | staking.md |
| INV-STAKE-5 | STAKE | withdraw only Unbonding and after unbondEndHeight | critical | StakingTest.test_exit_unbond_withdraw | | staking.md |
| INV-STAKE-6 | STAKE | activeCount == #Active | high | InvariantTest.invariant_STAKE_accounting | | staking.md |
| INV-STAKE-7 | STAKE | no delegation: bond only from operator's own payment | high | StakingTest.test_register_C1_wrongBond, test_unjail_topUp | | staking.md |
| INV-STAKE-8 | STAKE | bond slashable until Withdrawn | critical | StakingTest.test_unbonding_evidence_tombstones | | staking.md |
| INV-COMM-1 | COMM | committee ≤ P-COMM-size | critical | InvariantTest.invariant_COMM_shape | | committee.md |
| INV-COMM-2 | COMM | committee ≥ P-COMM-min_size | critical | InvariantTest.invariant_COMM_shape, CommitteeTest.test_emptyReadyList_noRotation | | committee.md |
| INV-COMM-3 | COMM | no duplicates; seated ⇔ in committee | critical | InvariantTest.invariant_COMM_shape | | committee.md |
| INV-COMM-4 | COMM | removals, additions ≤ max_change per epoch, evictions included | high | CommitteeTest.test_massJailing_capped, test_underfilled_growsFromPool, EvictTest.test_evict_sharesEpochBudget | Halmos `check_caps` (with eviction budget) | committee.md |
| INV-COMM-5 | COMM | new members were ready, Active, unseated | high | CommitteeTest.test_rotation_25 | | committee.md |
| INV-COMM-6 | COMM | committee is a pure function of state + seed | critical | CommitteeTest.test_deterministic | | committee.md |
| INV-COMM-7 | COMM | rotation removal only with a replacement | normal | CommitteeTest.test_rotation_25, test_emptyReadyList_noRotation | | committee.md |
| INV-COMM-8 | COMM | Evict never changes the committee size | high | EvictTest.test_evict_afterStreak_replacedOneForOne, test_evict_noReplacement_keepsMember | | committee.md |
| INV-COMM-9 | COMM | recovered state independent of the recovery signature set | critical | RecoveryTest.test_recover_drawIsDeterministic; localnet 2026-12-05 (late nodes, same app hash) | | committee.md |
| INV-RAND-1 | RAND | candidate list closed before reveals | critical | RandomTest.test_readyListClosedBeforeReveals | | randomness.md |
| INV-RAND-2 | RAND | one commit / one reveal per validator per epoch | high | RandomTest.test_reveal_checks | | randomness.md |
| INV-RAND-3 | RAND | reveal matches commitment | critical | RandomTest.test_reveal_checks | | randomness.md |
| INV-RAND-4 | RAND | mix independent of reveal order | high | RandomTest.test_mix_orderIndependent | | randomness.md |
| INV-RAND-5 | RAND | every non-revealer penalised | normal | RandomTest.test_noReveal_slashedAndJailed | | randomness.md |
| INV-FIN-1 | FIN | one counted attestation per validator per checkpoint | critical | FinalityTest.test_attest_checks | | finality.md |
| INV-FIN-2 | FIN | final ⇔ count × 3 > eligible × 2 | critical | FinalityTest.test_finalAtTwoThirds | | finality.md |
| INV-FIN-3 | FIN | lastFinal monotonic and canonical | critical | | | finality.md |
| INV-FIN-4 | FIN | conflicting finals need > 1/3 double-attesters | critical | | | finality.md |
| INV-FIN-5 | FIN | finality off the block-production path | high | FinalityTest.test_noAttestations_epochsContinue | | finality.md |
| INV-TOKEN-1 | TOKEN | total supply == 510 M forever | critical | InvariantTest.invariant_TOKEN1_noMintNoBurn (contract level); devnet supply check | | tokenomics.md |
| INV-TOKEN-2 | TOKEN | reserve ≥ totalAccrued == Σ accrued | critical | InvariantTest.invariant_TOKEN2_reserveSolvent | | tokenomics.md |
| INV-TOKEN-3 | TOKEN | release ≤ free × ppb | high | ReserveTest.testFuzz_settle_neverOverpays | | tokenomics.md |
| INV-TOKEN-4 | TOKEN | payouts ≤ pots | high | ReserveTest.test_allocation_neverExceedsPot, FinalityTest.test_attesterPay_withinBudget | | tokenomics.md |
| INV-TOKEN-5 | TOKEN | all fees and slashes to reserve | high | StakingTest.test_unbonding_evidence_tombstones (slash); spike-0009 (fees) | | tokenomics.md |
| INV-BRIDGE-1 | BRIDGE | updates always form a valid set | critical | go: x/sysvalset TestValidateSet | | bridge.md |
| INV-BRIDGE-2 | BRIDGE | system-call failure never halts blocks | critical | | | bridge.md |
| INV-BRIDGE-3 | BRIDGE | system entry points only from SYSTEM_CALLER | critical | StakingTest.test_systemEntryPoints_onlySystem | | bridge.md |
| INV-BRIDGE-4 | BRIDGE | consensus set == contract committee after success | critical | | | bridge.md |
| INV-BRIDGE-5 | BRIDGE | system gas not charged / not in block gas | normal | | | bridge.md |
| INV-CONS-1 | CONS | one committed block per height (< 1/3 Byzantine) | critical | | | consensus.md |
| INV-CONS-2 | CONS | power == 1 for every validator | high | | | consensus.md |
| INV-CONS-3 | CONS | evidence max age < unbonding | critical | | | consensus.md |
| INV-CONS-4 | CONS | no wall-clock in state | critical | | | consensus.md |
| INV-EXEC-1 | EXEC | deterministic state root | critical | | | execution.md |
| INV-EXEC-2 | EXEC | no fee burn; fees == reserve credit | high | | | execution.md |
| INV-EXEC-3 | EXEC | no user tx as SYSTEM_CALLER / into system-only entry points | critical | | | execution.md |
| INV-EXEC-4 | EXEC | no native message moves coin or validator state | high | spike-0009 devnet | | execution.md |
