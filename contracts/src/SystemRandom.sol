// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.39;

import {Sys, SlashKind, SystemBase, IStaking, IRandom} from "./System.sol";

/// @title RAND — commit-reveal epoch seed (docs/spec/randomness.md)
/// Commitment: keccak256(abi.encodePacked(bytes32 secret, uint64 id, uint32 revealEpoch)).
/// Seated members commit during epoch e for e+1 and reveal during e+1. Reveals XOR into a running
/// mix, so their order does not matter (INV-RAND-4). The seed is public at epoch end: not for apps.
contract SystemRandom is SystemBase, IRandom {
    error ErrNotSeated();
    error ErrZeroCommit();
    error ErrAlreadyCommitted();
    error ErrNoCommit();
    error ErrAlreadyRevealed();
    error ErrBadReveal();
    error ErrGenesis();

    event Committed(uint64 indexed id, uint32 epoch);
    event Revealed(uint64 indexed id, uint32 epoch);
    event RandomnessDegraded(uint32 indexed epoch);

    bool public initialized;
    bytes32 public mix;
    mapping(uint32 => mapping(uint64 => bytes32)) public commits; // reveal epoch -> id -> commitment
    mapping(uint32 => mapping(uint64 => bool)) public revealed;
    mapping(uint32 => uint64[]) internal committers; // ≤ COMM_SIZE per epoch (only seated can commit)
    mapping(uint32 => uint16) public revealCount;

    function initGenesis(bytes32 mix0) external onlyFrom(Sys.COMMITTEE) {
        if (initialized) revert ErrGenesis();
        initialized = true;
        mix = mix0;
    }

    function commit(bytes32 c) external {
        uint64 id = IStaking(Sys.STAKING).idOfDuty(msg.sender); // sent by the node's duty key (ADR-0013)
        if (id == 0 || !IStaking(Sys.STAKING).getValidator(id).seated) revert ErrNotSeated(); // C1
        if (c == 0) revert ErrZeroCommit();
        uint32 e = _epoch() + 1;
        if (commits[e][id] != 0) revert ErrAlreadyCommitted(); // C2
        commits[e][id] = c;
        committers[e].push(id);
        emit Committed(id, e);
    }

    function reveal(bytes32 secret) external {
        uint64 id = IStaking(Sys.STAKING).idOfDuty(msg.sender);
        uint32 e = _epoch();
        bytes32 c = commits[e][id];
        if (id == 0 || c == 0) revert ErrNoCommit(); // C1
        if (revealed[e][id]) revert ErrAlreadyRevealed(); // C2
        if (keccak256(abi.encodePacked(secret, id, e)) != c) revert ErrBadReveal(); // C3
        revealed[e][id] = true;
        revealCount[e] += 1;
        mix ^= keccak256(abi.encodePacked(secret, id)); // id bound: a copied reveal cannot cancel out
        emit Revealed(id, e);
    }

    /// Called inside COMMITTEE.onEpochEnd. Penalises missing reveals, returns the seed for epoch e.
    function finalizeSeed(uint32 e) external onlyFrom(Sys.COMMITTEE) returns (bytes32 seed) {
        uint64[] memory ids = committers[e];
        for (uint256 i; i < ids.length; ++i) {
            if (!revealed[e][ids[i]]) {
                IStaking(Sys.STAKING).slash(ids[i], Sys.NO_REVEAL_SLASH_PPM, SlashKind.NoReveal, false); // S1
            }
            delete commits[e][ids[i]];
            delete revealed[e][ids[i]];
        }
        delete committers[e];
        if (revealCount[e] == 0) emit RandomnessDegraded(e); // S2
        delete revealCount[e];
        seed = keccak256(abi.encodePacked(mix, "SEED", block.chainid, e)); // S3
    }

    function hasCommitted(uint32 e, uint64 id) external view returns (bool) {
        return commits[e][id] != 0;
    }

    function committerCount(uint32 e) external view returns (uint256) {
        return committers[e].length;
    }
}
