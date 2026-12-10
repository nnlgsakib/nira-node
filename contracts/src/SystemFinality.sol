// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.39;

import {ECDSA} from "@openzeppelin/contracts/utils/cryptography/ECDSA.sol";
import {Sys, Status, SlashKind, Validator, SystemBase, IStaking, IReserve} from "./System.sol";

/// @title FIN — whole-pool checkpoint finality (docs/spec/finality.md)
/// Every FIN_INTERVAL blocks the bridge opens a checkpoint; every Active validator's node signs
/// EIP-712 Attestation{height, blockHash} with its duty key and sends it as a zero-fee duty tx
/// (anyone may relay). An accepted attestation also marks the validator ready. Final when
/// attestCount * 3 > eligible * 2, eligible = activeCount snapshot at open.
/// The domain separator is computed per call: OZ EIP712 caches it in immutables, which a
/// genesis predeploy does not have.
contract SystemFinality is SystemBase {
    error ErrNotCheckpoint();
    error ErrNoBlockHash();
    error ErrAlreadyOpen();
    error ErrWindowClosed();
    error ErrBadSig();
    error ErrNotEligible();
    error ErrAlreadyAttested();
    error ErrWrongHash();
    error ErrSameHash();
    error ErrTooOld();

    event CheckpointOpened(uint64 indexed height, bytes32 hash, uint32 eligible, uint256 budget);
    event Attested(uint64 indexed id, uint64 indexed height);
    event CheckpointFinalized(uint64 indexed height, bytes32 hash);
    event DoubleAttestSlashed(uint64 indexed id, uint64 indexed height);

    bytes32 internal constant DOMAIN_TYPEHASH = keccak256("EIP712Domain(string name,string version,uint256 chainId)");
    bytes32 internal constant ATTESTATION_TYPEHASH = keccak256("Attestation(uint64 height,bytes32 blockHash)");

    struct Checkpoint {
        bytes32 hash;
        uint32 eligible;
        uint32 attestCount;
        bool isFinal;
        uint128 budget; // attester reward budget of this checkpoint
    }

    mapping(uint64 => Checkpoint) internal checkpoints;
    mapping(uint64 => mapping(uint256 => uint256)) internal attestedBits; // height -> id/256 -> bits
    uint64 public lastFinal;

    /// BRIDGE, at block h+1 for each checkpoint height h.
    function openCheckpoint(uint64 h) external onlySystem {
        if (h == 0 || h % Sys.FIN_INTERVAL != 0) revert ErrNotCheckpoint();
        bytes32 hash = blockhash(h);
        if (hash == 0) revert ErrNoBlockHash();
        Checkpoint storage cp = checkpoints[h];
        if (cp.hash != 0) revert ErrAlreadyOpen();
        uint256 budget = IReserve(Sys.RESERVE).allocateCheckpoint();
        uint32 eligible = IStaking(Sys.STAKING).activeCount();
        cp.hash = hash; // S1
        cp.eligible = eligible;
        // forge-lint: disable-next-line(unsafe-typecast)
        cp.budget = uint128(budget); // <= total supply (5.1e26) < 2^128
        emit CheckpointOpened(h, hash, eligible, budget);
        if (h >= 2 * Sys.FIN_INTERVAL) {
            uint64 old = h - 2 * Sys.FIN_INTERVAL; // S2 prune, keep the last final one
            if (old != lastFinal) delete checkpoints[old];
        }
    }

    function attest(uint64 id, uint64 h, bytes32 blockHash, bytes calldata sig) external {
        Checkpoint storage cp = checkpoints[h];
        if (cp.hash == 0 || block.number > h + Sys.FIN_INTERVAL) revert ErrWindowClosed(); // C1
        Validator memory v = IStaking(Sys.STAKING).getValidator(id);
        if (v.duty == address(0) || _signer(h, blockHash, sig) != v.duty) revert ErrBadSig(); // C2
        if (v.status != Status.Active || v.activeSince > h) revert ErrNotEligible(); // C3 => count <= eligible
        // forge-lint: disable-next-line(incorrect-shift)
        uint256 bit = 1 << (id & 255); // bit (id mod 256) of word id / 256
        if (attestedBits[h][id >> 8] & bit != 0) revert ErrAlreadyAttested(); // C4
        if (blockHash != cp.hash) revert ErrWrongHash(); // C5
        attestedBits[h][id >> 8] |= bit; // E1
        uint32 count = ++cp.attestCount;
        uint256 pay = cp.budget / cp.eligible; // round down; Σ over checkpoint <= budget
        if (pay != 0) IReserve(Sys.RESERVE).payAttester(id, pay); // E2
        emit Attested(id, h);
        IStaking(Sys.STAKING).markReady(id); // attesting = online: enters the next draw list
        if (!cp.isFinal && uint256(count) * 3 > uint256(cp.eligible) * 2) {
            cp.isFinal = true; // E3
            if (h > lastFinal) lastFinal = h;
            emit CheckpointFinalized(h, cp.hash);
        }
    }

    function reportDoubleAttest(uint64 id, uint64 h, bytes32 hashA, bytes calldata sigA, bytes32 hashB, bytes calldata sigB)
        external
    {
        if (hashA == hashB) revert ErrSameHash(); // C1
        if (h == 0 || h % Sys.FIN_INTERVAL != 0 || h >= block.number) revert ErrNotCheckpoint(); // C0: a past checkpoint height
        IStaking st = IStaking(Sys.STAKING);
        if (id == 0 || st.dutyOf(_signer(h, hashA, sigA), h) != id || st.dutyOf(_signer(h, hashB, sigB), h) != id) {
            revert ErrBadSig(); // C2: both signed by a key that was this id's duty key at h
        }
        if (block.number > h + Sys.EVIDENCE_MAX_AGE) revert ErrTooOld(); // C3
        st.slash(id, Sys.SLASH_DOUBLE_ATTEST_PPM, SlashKind.DoubleAttest, true); // E1
        emit DoubleAttestSlashed(id, h);
    }

    // ------------------------------------------------------------------ views

    function lastFinalized() external view returns (uint64 height, bytes32 hash) {
        return (lastFinal, checkpoints[lastFinal].hash);
    }

    function checkpoint(uint64 h) external view returns (Checkpoint memory) {
        return checkpoints[h];
    }

    function hasAttested(uint64 h, uint64 id) external view returns (bool) {
        // forge-lint: disable-next-line(incorrect-shift)
        return attestedBits[h][id >> 8] & (1 << (id & 255)) != 0;
    }

    function domainSeparator() public view returns (bytes32) {
        return keccak256(abi.encode(DOMAIN_TYPEHASH, keccak256("ChainCheckpoint"), keccak256("1"), block.chainid));
    }

    /// EIP-712 digest validators sign (sidecar uses eth_signTypedData_v4 with the same domain).
    function digest(uint64 h, bytes32 blockHash) public view returns (bytes32) {
        bytes32 structHash = keccak256(abi.encode(ATTESTATION_TYPEHASH, h, blockHash));
        return keccak256(abi.encodePacked("\x19\x01", domainSeparator(), structHash));
    }

    /// Reverts ErrBadSig on any malformed or malleable signature (OZ ECDSA rejects high-s), so a
    /// bad signature can never "match" the zero operator of an unregistered id.
    function _signer(uint64 h, bytes32 blockHash, bytes calldata sig) internal view returns (address a) {
        ECDSA.RecoverError err;
        (a, err,) = ECDSA.tryRecoverCalldata(digest(h, blockHash), sig);
        if (err != ECDSA.RecoverError.NoError || a == address(0)) revert ErrBadSig();
    }
}
