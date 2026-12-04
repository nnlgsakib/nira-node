// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.39;

import {Base} from "./Base.t.sol";
import {Sys} from "../src/System.sol";

/// Mainnet-parameter worst case for the bridge gas caps (P-BRIDGE: 30M per epoch transition,
/// 3M per block call). Run with the default (mainnet) profile: COMM_SIZE 100, MAX_CHANGE 33.
contract ScaleTest is Base {
    uint256 constant POOL = 500; // validators beyond the genesis committee

    function setUp() public {
        _genesis(Sys.COMM_SIZE);
        for (uint256 i = 1000; i < 1000 + POOL; ++i) register(i);
        for (uint256 k; k < POOL / Sys.MAX_ACTIVATIONS_PER_EPOCH + 1; ++k) epoch();
    }

    function test_worstCaseEpochTransition() public {
        require(Sys.COMM_SIZE == 100, "run with the mainnet profile");
        uint64[] memory members = committeeIds();
        // every member commits for the next epoch, and then none of them reveals (100 slashes)
        for (uint256 i; i < members.length; ++i) {
            address duty = v(members[i]).duty;
            vm.prank(duty);
            rnd.commit(keccak256(abi.encode(i)));
        }
        epoch();
        // big ready list for the draw; another 100 registrations to activate; 100 exits queued
        for (uint256 i = 1000; i < 1000 + POOL; ++i) {
            if (!v(idOf(i)).seated) ready(i);
        }
        for (uint256 i = 2000; i < 2100; ++i) register(i);
        for (uint256 i = 1000; i < 1100; ++i) {
            if (!v(idOf(i)).seated) {
                vm.prank(opAddr(i));
                st.requestExit();
            }
        }
        // the inactivity sweep runs (finality working) and finds the 256 scanned ids inactive
        vm.store(Sys.FINALITY, bytes32(uint256(2)), bytes32(uint256(block.number)));
        signBlocks(Sys.EPOCH_LENGTH / 10); // all 100 members sign: full settlement work

        vm.roll(block.number + Sys.EPOCH_LENGTH);
        _cool();
        vm.prank(Sys.SYSTEM_CALLER);
        uint256 g = gasleft();
        comm.onEpochEnd(0);
        g -= gasleft();
        emit log_named_uint("onEpochEnd gas (worst case, mainnet params)", g);
        assertLt(g, 30_000_000);
    }

    /// Fresh block: every system-contract slot is cold again, as in a real block.
    function _cool() internal {
        vm.cool(Sys.STAKING);
        vm.cool(Sys.COMMITTEE);
        vm.cool(Sys.RANDOM);
        vm.cool(Sys.FINALITY);
        vm.cool(Sys.RESERVE);
    }

    function test_recordSignersMaxCommittee() public {
        (, bytes32[] memory keys) = comm.getCommittee();
        address[] memory s = new address[](keys.length);
        for (uint256 i; i < keys.length; ++i) s[i] = st.consAddr(keys[i]);
        vm.prank(Sys.SYSTEM_CALLER);
        st.recordSigners(1, s, new address[](0)); // epoch counters already set, like a running chain
        _cool();
        vm.prank(Sys.SYSTEM_CALLER);
        uint256 g = gasleft();
        st.recordSigners(2, s, new address[](0));
        g -= gasleft();
        emit log_named_uint("recordSigners gas (100 signers)", g);
        assertLt(g, 3_000_000);
    }

    /// Worst block for the bridge's mid-epoch calls: 33 of 100 members silent for EVICT_AFTER
    /// blocks (the most a live chain can have), all due at once and all replaced.
    function test_worstCaseEviction() public {
        require(Sys.COMM_SIZE == 100, "run with the mainnet profile");
        for (uint256 i = 1000; i < 1000 + POOL; ++i) {
            if (!v(idOf(i)).seated) ready(i);
        }
        epoch();
        epoch(); // this draw reads the list filled above: the ready pool is now the eviction pool
        for (uint256 i = 1000; i < 1000 + POOL; ++i) {
            if (!v(idOf(i)).seated) ready(i); // live: attested this epoch
        }
        (uint64[] memory ids, bytes32[] memory keys) = comm.getCommittee();
        uint256 nAbsent = Sys.MAX_CHANGE;
        address[] memory signers = new address[](ids.length - nAbsent);
        address[] memory absent = new address[](nAbsent);
        for (uint256 i; i < ids.length; ++i) {
            if (i < nAbsent) absent[i] = st.consAddr(keys[i]);
            else signers[i - nAbsent] = st.consAddr(keys[i]);
        }
        vm.roll(block.number + Sys.EVICT_AFTER);
        _cool();
        vm.prank(Sys.SYSTEM_CALLER);
        uint256 g = gasleft();
        uint64[] memory due = st.recordSigners(uint64(block.number), signers, absent);
        g -= gasleft();
        emit log_named_uint("recordSigners gas (67 signers, 33 absent)", g);
        assertLt(g, 3_000_000);
        assertEq(due.length, nAbsent);

        _cool();
        vm.prank(Sys.SYSTEM_CALLER);
        g = gasleft();
        (bytes32[] memory next,) = comm.evict(due);
        g -= gasleft();
        emit log_named_uint("evict gas (33 members, worst case)", g);
        assertLt(g, 30_000_000);
        assertEq(next.length, ids.length);
        assertEq(comm.evictedIn(comm.currentEpoch()), nAbsent);
    }
}
