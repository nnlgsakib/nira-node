# Parameters

All parameters change only through a coordinated chain upgrade (ADR-0005). Height-based durations assume 2 s blocks.

| ID | Component | Type | Default | Min | Max | Unit | Changed by | Spec |
|---|---|---|---|---|---|---|---|---|
| P-STAKE-bond | STAKE | Amount | 100,000 | 10,000 | 1,000,000 | coin | upgrade + migration | staking.md |
| P-STAKE-unbonding_blocks | STAKE | Height | 907,200 (21 d) | 302,400 | 2,592,000 | blocks | upgrade | staking.md |
| P-STAKE-slash_double_sign | STAKE | Ratio | 100% | 5% | 100% | of bond | upgrade | staking.md |
| P-STAKE-slash_downtime | STAKE | Ratio | 0% | 0% | 5% | of bond | upgrade | staking.md |
| P-STAKE-min_signed_ratio | STAKE | Ratio | 50% | 5% | 95% | of epoch blocks | upgrade | staking.md |
| P-STAKE-jail_epochs | STAKE | Epoch | 24 | 1 | 720 | epochs | upgrade | staking.md |
| P-STAKE-key_rotation_cooldown | STAKE | Epoch | 168 | 1 | 8,760 | epochs | upgrade | staking.md |
| P-STAKE-inactivity_epochs | STAKE | Epoch | 2 | 1 | 24 | epochs | upgrade | staking.md |
| P-STAKE-inactivity_scan | STAKE | uint | 256 | 1 | 4,096 | ids/epoch | upgrade | staking.md |
| P-COMM-size | COMM | uint16 | 100 | 4 | 150 | seats | upgrade | committee.md |
| P-COMM-rotation | COMM | uint16 | 25 | 0 | size/3 | seats/epoch | upgrade | committee.md |
| P-COMM-max_change | COMM | uint16 | 33 | 1 | size/3 | seats/epoch | upgrade | committee.md |
| P-COMM-min_size | COMM | uint16 | 4 | 4 | size | seats | upgrade | committee.md |
| P-COMM-max_draw_attempts | COMM | uint16 | 200 | size | 4 × size | draws | upgrade | committee.md |
| P-COMM-epoch_length | COMM | uint32 | 1,800 (1 h) | 300 | 14,400 | blocks | upgrade | committee.md |
| P-RAND-no_reveal_slash | RAND | Ratio | 1% | 0% | 10% | of bond | upgrade | randomness.md |
| P-FIN-interval | FIN | uint32 | 300 (10 min) | 100 | 1,800 | blocks | upgrade | finality.md |
| P-FIN-slash_double_attest | FIN | Ratio | 100% | 50% | 100% | of bond | upgrade | finality.md |
| P-FIN-halt_timeout | FIN | Duration | 30 min | 10 min | 24 h | wall-clock (app.toml `recovery-halt-timeout`) | operator | finality.md |
| P-COMM-evict_after | COMM | uint64 | 150 (devnet 15) | 10 | epoch_length | consecutive missed blocks | chain upgrade | committee.md |
| P-COMM-evict_draw_attempts | COMM | uint16 | 16 | 1 | 64 | draws | chain upgrade | committee.md |
| P-TOKEN-total_supply | TOKEN | Amount | 510,000,000 | — | — | coin | constant | tokenomics.md |
| P-TOKEN-reserve_genesis | TOKEN | Amount | 153,000,000 | — | — | coin | genesis | tokenomics.md |
| P-TOKEN-admin_genesis | TOKEN | Amount | 357,000,000 | — | — | coin | genesis | tokenomics.md |
| P-TOKEN-decimals | TOKEN | uint8 | 18 | — | — | — | constant | tokenomics.md |
| P-TOKEN-release_ppb | TOKEN | uint32 | 12,027 (≈ 10%/yr) | 0 | 50,000 | ppb/epoch | upgrade | tokenomics.md |
| P-TOKEN-committee_share | TOKEN | Ratio | 70% | 50% | 90% | of release | upgrade | tokenomics.md |
| P-TOKEN-fee_to_reserve | TOKEN | Ratio | 100% | 100% | 100% | of fees | constant | tokenomics.md |
| P-BRIDGE-block_gas | BRIDGE | uint64 | 3,000,000 | 1,000,000 | 10,000,000 | gas | upgrade | bridge.md |
| P-BRIDGE-epoch_gas | BRIDGE | uint64 | 30,000,000 | 10,000,000 | 100,000,000 | gas | upgrade | bridge.md |
| P-BRIDGE-max_evidence_per_block | BRIDGE | uint16 | 16 | 1 | 64 | items | upgrade | bridge.md |
| P-CONS-block_time_target | CONS | Duration | 2 s | 1 s | 6 s | s | upgrade | consensus.md |
| P-CONS-voting_power | CONS | uint | 1 | 1 | 1 | per validator | constant | consensus.md |
| P-CONS-max_block_gas | CONS | uint64 | 30,000,000 | 10,000,000 | 100,000,000 | gas | upgrade | consensus.md |
| P-CONS-max_block_bytes | CONS | uint32 | 4 MiB | 1 MiB | 16 MiB | bytes | upgrade | consensus.md |
| P-CONS-evidence_max_age_blocks | CONS | Height | 604,800 (14 d) | 100,800 | < unbonding | blocks | upgrade | consensus.md |
| P-EXEC-evm_fork | EXEC | Enum | TBD (Q12) | — | — | — | upgrade | execution.md |
| P-EXEC-chain_id | EXEC | uint64 | TBD (Q1) | — | — | — | constant | execution.md |
| P-EXEC-min_base_fee | EXEC | Amount | 1 gwei (Q13; feemarket `min_gas_price` in genesis) | 0.01 gwei | 1,000 gwei | wei/gas | upgrade | execution.md |
| P-EXEC-base_fee_change_denominator | EXEC | uint | 8 | 8 | 50 | — | upgrade | execution.md |
| P-EXEC-max_tx_gas | EXEC | uint64 | 16,777,216 | 1,000,000 | max_block_gas | gas | upgrade | execution.md |

Cross-parameter constraints: `P-COMM-epoch_length % P-FIN-interval == 0`; `P-CONS-evidence_max_age_blocks < P-STAKE-unbonding_blocks`; `P-COMM-rotation ≤ P-COMM-max_change ≤ P-COMM-size / 3`.
