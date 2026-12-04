// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.39;

import {P} from "params/Params.sol";

/// @notice Fixed addresses and parameters of the system contracts.
/// System contracts are predeployed at genesis (runtime code + storage), never constructed, and
/// replaced only by a coordinated chain upgrade (ADR-0005). Therefore: no constructors, no
/// immutables, no proxies; every parameter is a constant (docs/spec/parameters.md) and changing
/// one means shipping new code in an upgrade. Network-tunable values come from params/Params.sol
/// (mainnet/testnet: src/params/mainnet, devnet: src/params/devnet via FOUNDRY_PROFILE=devnet).
library Sys {
    // --- addresses ---------------------------------------------------------------------------
    address internal constant SYSTEM_CALLER = 0xffffFFFfFFffffffffffffffFfFFFfffFFFfFFfE; // no key (BRIDGE)
    address internal constant STAKING = 0x0000000000000000000000000000000000001000;
    address internal constant COMMITTEE = 0x0000000000000000000000000000000000001001;
    address internal constant RANDOM = 0x0000000000000000000000000000000000001002;
    address internal constant FINALITY = 0x0000000000000000000000000000000000001003;
    address internal constant RESERVE = 0x0000000000000000000000000000000000001004;
    address internal constant ED25519 = 0x0000000000000000000000000000000000000E25; // precompile (Q14)

    // --- STAKE ---------------------------------------------------------------------------------
    uint256 internal constant BOND = 100_000 ether;
    uint64 internal constant UNBONDING_BLOCKS = P.UNBONDING_BLOCKS;
    uint32 internal constant SLASH_DOUBLE_SIGN_PPM = 1_000_000;
    uint32 internal constant SLASH_DOWNTIME_PPM = 0;
    uint32 internal constant MIN_SIGNED_PCT = 50;
    uint32 internal constant JAIL_EPOCHS = P.JAIL_EPOCHS;
    uint32 internal constant KEY_ROTATION_COOLDOWN = P.KEY_ROTATION_COOLDOWN;
    uint256 internal constant MAX_ACTIVATIONS_PER_EPOCH = 100; // bounds epoch gas (spec deviation, see CHAIN.md)
    uint256 internal constant MAX_EXITS_PER_EPOCH = 100;
    uint256 internal constant MAX_EVIDENCE_PER_BLOCK = 16;
    uint32 internal constant INACTIVITY_EPOCHS = 2; // Active with no attestation in this many full epochs => jailed (Q18)
    uint256 internal constant INACTIVITY_SCAN = 256; // validators checked per epoch transition (bounded sweep)

    // --- COMM ----------------------------------------------------------------------------------
    uint256 internal constant COMM_SIZE = P.COMM_SIZE;
    uint256 internal constant ROTATION = P.ROTATION;
    uint256 internal constant MAX_CHANGE = P.MAX_CHANGE;
    uint256 internal constant MIN_SIZE = P.MIN_SIZE;
    uint256 internal constant MAX_DRAW_ATTEMPTS = P.MAX_DRAW_ATTEMPTS;
    uint64 internal constant EPOCH_LENGTH = P.EPOCH_LENGTH;
    uint64 internal constant EVICT_AFTER = P.EVICT_AFTER;
    uint256 internal constant EVICT_DRAW_ATTEMPTS = 16; // replacement draws tried per eviction

    // --- RAND ----------------------------------------------------------------------------------
    uint32 internal constant NO_REVEAL_SLASH_PPM = 10_000; // 1%

    // --- FIN -----------------------------------------------------------------------------------
    uint64 internal constant FIN_INTERVAL = P.FIN_INTERVAL;
    uint32 internal constant SLASH_DOUBLE_ATTEST_PPM = 1_000_000;
    uint64 internal constant EVIDENCE_MAX_AGE = P.EVIDENCE_MAX_AGE;

    // --- TOKEN ---------------------------------------------------------------------------------
    uint256 internal constant RELEASE_PPB = 12_027;
    uint256 internal constant COMMITTEE_SHARE_PCT = 70;
    uint256 internal constant CHECKPOINTS_PER_EPOCH = EPOCH_LENGTH / FIN_INTERVAL;

    uint32 internal constant PPM = 1_000_000;
}

enum Status {
    None,
    Pending,
    Active,
    Jailed,
    Exiting,
    Unbonding,
    Withdrawn,
    Tombstoned
}

enum SlashKind {
    DoubleSign,
    DoubleAttest,
    Downtime,
    NoReveal,
    Inactivity
}

struct Validator {
    // slot 0
    address operator;
    Status status;
    bool seated;
    bool tombstoned; // sticky: survives the Tombstoned -> Unbonding -> Withdrawn path (INV-STAKE-4)
    uint32 activationEpoch;
    // slot 1
    bytes32 consPubKey;
    // slot 2
    uint96 bond;
    uint64 activeSince;
    uint32 jailedUntilEpoch;
    uint32 rotationEpochPlus1; // epoch of last key rotation + 1; 0 = never
    uint32 readyEpoch;
    // slot 3 (touched every block by recordSigners)
    uint64 unbondEndHeight;
    uint32 signEpoch;
    uint32 signCount;
    uint64 lastSigned; // block that recorded this validator's last commit signature (or its seating)
    // slot 4
    address duty; // node-held duty key: attest, commit/reveal, unjail after downtime (ADR-0013)
}

interface IStaking {
    function getValidator(uint64 id) external view returns (Validator memory);
    function idOfOperator(address op) external view returns (uint64);
    function idOfDuty(address duty) external view returns (uint64);
    function dutyOf(address signer, uint64 height) external view returns (uint64);
    function markReady(uint64 id) external;
    function activeCount() external view returns (uint32);
    function lastId() external view returns (uint64);
    function signedIn(uint64 id, uint32 epoch) external view returns (uint32);
    function readyLength(uint32 epoch) external view returns (uint256);
    function readyAt(uint32 epoch, uint256 i) external view returns (uint64);
    function drawable(uint64 id) external view returns (bool);
    function lastAttestEpoch(uint64 id) external view returns (uint32);
    function statusOf(uint64[] calldata ids) external view returns (Status[] memory);
    function keysOf(uint64[] calldata ids) external view returns (bytes32[] memory keys, address[] memory ops);
    function genesisRegister(address[] calldata ops, bytes32[] calldata keys, address[] calldata duties)
        external
        returns (uint64[] memory ids);
    function onEpochEndStake(uint32 e, uint64[] calldata fullEpochMembers) external;
    function setSeated(uint64[] calldata ids, bool seated) external;
    function slash(uint64 id, uint32 ppm, SlashKind kind, bool tombstone) external;
}

interface ICommittee {
    function currentEpoch() external view returns (uint32);
}

interface IFinality {
    function lastFinal() external view returns (uint64);
}

interface IRandom {
    function mix() external view returns (bytes32);
    function finalizeSeed(uint32 e) external returns (bytes32);
    function initGenesis(bytes32 mix0) external;
}

interface IReserve {
    function settleEpoch(uint32 e, uint64[] calldata ids, uint32[] calldata counts) external;
    function allocateCheckpoint() external returns (uint256);
    function payAttester(uint64 id, uint256 amount) external;
}

/// Custom precompile (Q14). Verifies an ed25519 signature; returns false on any malformed input
/// (wrong length, non-canonical or invalid point), never reverts.
interface IEd25519 {
    function verify(bytes32 pubKey, bytes calldata signature, bytes calldata message) external view returns (bool);
}

abstract contract SystemBase {
    error ErrNotSystem();
    error ErrNotAuthorized();

    modifier onlySystem() {
        if (msg.sender != Sys.SYSTEM_CALLER) revert ErrNotSystem();
        _;
    }

    modifier onlyFrom(address a) {
        if (msg.sender != a) revert ErrNotAuthorized();
        _;
    }

    function _epoch() internal view returns (uint32) {
        return ICommittee(Sys.COMMITTEE).currentEpoch();
    }

    /// ceil(amount * ppm / 1e6), capped at amount (slashes round in the protocol's favour).
    function _ppmCeil(uint256 amount, uint32 ppm) internal pure returns (uint256 r) {
        r = (amount * ppm + Sys.PPM - 1) / Sys.PPM;
        if (r > amount) r = amount;
    }
}
