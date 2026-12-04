// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.39;

/// Network-tunable parameters — devnet (nira_9988991-1) only: a 7-seat committee and short
/// epochs so a 10-node network exercises rotation, jailing, unbonding and finality in minutes.
/// Build with `FOUNDRY_PROFILE=devnet forge build` (output: out-devnet/).
library P {
    uint256 internal constant COMM_SIZE = 7;
    uint256 internal constant ROTATION = 2;
    uint256 internal constant MAX_CHANGE = 2; // <= COMM_SIZE / 3
    uint256 internal constant MIN_SIZE = 4;
    uint256 internal constant MAX_DRAW_ATTEMPTS = 28;
    uint64 internal constant EPOCH_LENGTH = 60;
    uint64 internal constant EVICT_AFTER = 15; // consecutive missed blocks ⇒ replaced mid-epoch
    uint64 internal constant FIN_INTERVAL = 30;
    uint64 internal constant UNBONDING_BLOCKS = 600;
    uint64 internal constant EVIDENCE_MAX_AGE = 300;
    uint32 internal constant JAIL_EPOCHS = 2;
    uint32 internal constant KEY_ROTATION_COOLDOWN = 2;
}
