// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.39;

import {Test} from "forge-std/Test.sol";
import {Sys, Status, Validator} from "../src/System.sol";
import {SystemStaking} from "../src/SystemStaking.sol";
import {SystemCommittee} from "../src/SystemCommittee.sol";
import {SystemRandom} from "../src/SystemRandom.sol";
import {SystemFinality} from "../src/SystemFinality.sol";
import {SystemReserve} from "../src/SystemReserve.sol";

/// Test stand-in for the ed25519 precompile (Q14): a "signature" is
/// keccak256(pubKey || message) || pubKey. The real precompile is tested in Go.
contract MockEd25519 {
    function verify(bytes32 pk, bytes calldata sig, bytes calldata m) external pure returns (bool) {
        return keccak256(sig) == keccak256(abi.encodePacked(keccak256(abi.encodePacked(pk, m)), pk));
    }
}

abstract contract Base is Test {
    SystemStaking internal st = SystemStaking(payable(Sys.STAKING));
    SystemCommittee internal comm = SystemCommittee(Sys.COMMITTEE);
    SystemRandom internal rnd = SystemRandom(Sys.RANDOM);
    SystemFinality internal fin = SystemFinality(Sys.FINALITY);
    SystemReserve internal res = SystemReserve(payable(Sys.RESERVE));

    uint256 internal constant RESERVE_GENESIS = 153_000_000 ether;
    uint256 internal constant PK0 = 0xA11CE; // operator private keys are PK0 + index
    uint256 internal constant DUTY0 = 0xD077; // duty (node) private keys are DUTY0 + index

    /// Places runtime code at the system addresses exactly like the genesis predeploy (no constructor).
    function _predeploy() internal {
        vm.etch(Sys.STAKING, address(new SystemStaking()).code);
        vm.etch(Sys.COMMITTEE, address(new SystemCommittee()).code);
        vm.etch(Sys.RANDOM, address(new SystemRandom()).code);
        vm.etch(Sys.FINALITY, address(new SystemFinality()).code);
        vm.etch(Sys.RESERVE, address(new SystemReserve()).code);
        vm.etch(Sys.ED25519, address(new MockEd25519()).code);
        vm.deal(Sys.RESERVE, RESERVE_GENESIS);
    }

    function _genesis(uint256 n) internal {
        _predeploy();
        address[] memory ops = new address[](n);
        bytes32[] memory keys = new bytes32[](n);
        address[] memory duties = new address[](n);
        for (uint256 i; i < n; ++i) {
            ops[i] = opAddr(i);
            keys[i] = consKey(i);
            duties[i] = dutyAddr(i);
        }
        vm.deal(Sys.STAKING, n * Sys.BOND);
        vm.prank(Sys.SYSTEM_CALLER);
        comm.initGenesis(ops, keys, duties);
        vm.roll(1);
    }

    // ------------------------------------------------------------------ identities

    function opAddr(uint256 i) internal pure returns (address) {
        return vm.addr(PK0 + i);
    }

    function dutyAddr(uint256 i) internal pure returns (address) {
        return vm.addr(DUTY0 + i);
    }

    function consKey(uint256 i) internal pure returns (bytes32) {
        return keccak256(abi.encodePacked("cons", i));
    }

    function pop(bytes32 key, bytes memory tag, address op) internal view returns (bytes memory) {
        bytes memory m = abi.encodePacked(tag, block.chainid, op);
        return abi.encodePacked(keccak256(abi.encodePacked(key, m)), key);
    }

    /// Duty key proof: the duty key `pk` signs STAKING.dutyDigest(op), built here byte for byte
    /// (no external call: it would consume vm.prank / expectRevert).
    function dpop(uint256 pk, address op) internal view returns (bytes memory) {
        (uint8 vv, bytes32 r, bytes32 s) = vm.sign(pk, keccak256(abi.encodePacked("nira-duty-key-v1", block.chainid, op)));
        return abi.encodePacked(r, s, vv);
    }

    function idOf(uint256 i) internal view returns (uint64) {
        return st.idOfOperator(opAddr(i));
    }

    function v(uint64 id) internal view returns (Validator memory) {
        return st.getValidator(id);
    }

    // ------------------------------------------------------------------ actions

    function register(uint256 i) internal returns (uint64) {
        address op = opAddr(i);
        vm.deal(op, op.balance + Sys.BOND);
        vm.prank(op);
        st.register{value: Sys.BOND}(consKey(i), pop(consKey(i), "REGISTER", op), dutyAddr(i), dpop(DUTY0 + i, op));
        return st.idOfOperator(op);
    }

    /// What an accepted attestation does (FINALITY -> STAKING.markReady).
    function ready(uint256 i) internal {
        uint64 id = idOf(i); // before prank: prank applies to the next call
        vm.prank(Sys.FINALITY);
        st.markReady(id);
    }

    function committeeIds() internal view returns (uint64[] memory ids) {
        (ids,) = comm.getCommittee();
    }

    /// Records `blocks` blocks signed by every committee member except those in `skip`.
    function signBlocks(uint256 blocks, uint64[] memory skip) internal {
        (uint64[] memory ids, bytes32[] memory keys) = comm.getCommittee();
        address[] memory signers = new address[](ids.length);
        uint256 n;
        for (uint256 i; i < ids.length; ++i) {
            bool s;
            for (uint256 k; k < skip.length; ++k) {
                if (skip[k] == ids[i]) s = true;
            }
            if (!s) signers[n++] = st.consAddr(keys[i]);
        }
        assembly {
            mstore(signers, n)
        }
        for (uint256 b; b < blocks; ++b) {
            vm.prank(Sys.SYSTEM_CALLER);
            st.recordSigners(uint64(block.number), signers, new address[](0));
        }
    }

    function signBlocks(uint256 blocks) internal {
        signBlocks(blocks, new uint64[](0));
    }

    function endEpoch() internal returns (bytes32[] memory keys, address[] memory ops) {
        vm.roll(block.number + Sys.EPOCH_LENGTH);
        vm.prank(Sys.SYSTEM_CALLER);
        return comm.onEpochEnd(0);
    }

    /// Normal epoch: everyone signs, then the transition runs.
    function epoch() internal returns (bytes32[] memory, address[] memory) {
        signBlocks(10);
        return endEpoch();
    }

    function one(uint64 id) internal pure returns (uint64[] memory a) {
        a = new uint64[](1);
        a[0] = id;
    }
}
