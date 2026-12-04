// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.39;

/// Network-tunable parameters — mainnet (nira_9988990-1) and testnet (nira_9988992-1).
/// Values: docs/spec/parameters.md. Must match the x/sysvalset genesis params (epoch_length,
/// fin_interval, max_size, max_change) and CometBFT evidence.max_age_num_blocks.
library P {
    uint256 internal constant COMM_SIZE = 100;
    uint256 internal constant ROTATION = 25;
    uint256 internal constant MAX_CHANGE = 33;
    uint256 internal constant MIN_SIZE = 4;
    uint256 internal constant MAX_DRAW_ATTEMPTS = 200;
    uint64 internal constant EPOCH_LENGTH = 1_800; // ≈ 1 h at 2 s
    uint64 internal constant EVICT_AFTER = 150; // ≈ 5 min of consecutive missed blocks ⇒ replaced mid-epoch
    uint64 internal constant FIN_INTERVAL = 300; // ≈ 10 min
    uint64 internal constant UNBONDING_BLOCKS = 907_200; // 21 d
    uint64 internal constant EVIDENCE_MAX_AGE = 604_800; // 14 d (< unbonding)
    uint32 internal constant JAIL_EPOCHS = 24;
    uint32 internal constant KEY_ROTATION_COOLDOWN = 168;
}
