// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.39;

import {Base} from "./Base.t.sol";
import {Sys, Status, SystemBase, SlashKind as SlashKindT} from "../src/System.sol";
import {SystemCommittee} from "../src/SystemCommittee.sol";

/// Halt recovery: COMMITTEE.recover seats a committee drawn only from the recovery signers.
contract RecoveryTest is Base {
    function setUp() public {
        _genesis(7); // ids 1..7 seated
        for (uint256 i = 10; i < 15; ++i) register(i); // ids 8..12
        epoch(); // activated, unseated (none ready)
    }

    /// Pool (12 Active) larger than the devnet committee or not: the committee is drawn from the
    /// whole Active pool, never from who signed, so any valid signature set gives the same chain.
    function test_recover_drawsFromActivePool() public {
        uint32 e = comm.currentEpoch();
        vm.prank(Sys.SYSTEM_CALLER);
        (bytes32[] memory keys,) = comm.recover(100);
        uint256 want = Sys.COMM_SIZE < 12 ? Sys.COMM_SIZE : 12;
        assertEq(keys.length, want);
        uint64[] memory c = committeeIds();
        uint256 seated;
        for (uint64 id = 1; id <= 12; ++id) {
            assertEq(uint8(v(id).status), uint8(Status.Active)); // no jail, no slash
            assertEq(v(id).bond, Sys.BOND);
            if (v(id).seated) seated++;
        }
        assertEq(seated, c.length);
        for (uint256 i = 1; i < c.length; ++i) assertLt(c[i - 1], c[i]); // sorted
        assertEq(comm.seatedEpoch(c[0]), e + 1); // not judged for downtime in the halt epoch
        assertEq(comm.currentEpoch(), e);
        epoch(); // normal transitions continue
        epoch();
    }

    function test_recover_skipsInactive() public {
        uint64 jailed = 9;
        vm.prank(Sys.RANDOM);
        st.slash(jailed, 0, SlashKindT.NoReveal, false);
        vm.prank(Sys.SYSTEM_CALLER);
        comm.recover(100);
        assertFalse(v(jailed).seated);

        vm.expectRevert(SystemBase.ErrNotSystem.selector);
        comm.recover(100);
    }

    /// More Active validators than seats: COMM_SIZE drawn, deterministically per halt height.
    function test_recover_drawIsDeterministic() public {
        uint256 n = Sys.COMM_SIZE + 20;
        for (uint256 i = 100; i < 100 + n; ++i) register(i);
        for (uint256 k; k < n / Sys.MAX_ACTIVATIONS_PER_EPOCH + 1; ++k) epoch();
        uint256 snap = vm.snapshotState();
        vm.prank(Sys.SYSTEM_CALLER);
        comm.recover(555);
        uint64[] memory a = committeeIds();
        vm.revertToState(snap);
        vm.prank(Sys.SYSTEM_CALLER);
        comm.recover(555);
        uint64[] memory b = committeeIds();
        assertEq(a.length, Sys.COMM_SIZE);
        assertEq(keccak256(abi.encode(a)), keccak256(abi.encode(b)));
        vm.revertToState(snap);
        vm.prank(Sys.SYSTEM_CALLER);
        comm.recover(556);
        assertTrue(keccak256(abi.encode(committeeIds())) != keccak256(abi.encode(a))); // new halt, new draw
    }
}
