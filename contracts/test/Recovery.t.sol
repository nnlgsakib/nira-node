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

    function _ids(uint64 a, uint64 b, uint64 c, uint64 d, uint64 e5) internal pure returns (uint64[] memory r) {
        r = new uint64[](5);
        (r[0], r[1], r[2], r[3], r[4]) = (a, b, c, d, e5);
    }

    function test_recover_seatsOnlySigners() public {
        uint64[] memory signers = _ids(2, 3, 8, 9, 12); // 2 old members + 3 pool validators
        uint32 e = comm.currentEpoch();
        vm.prank(Sys.SYSTEM_CALLER);
        (bytes32[] memory keys,) = comm.recover(100, signers);
        assertEq(keys.length, 5); // pool < COMM_SIZE: every signer seated
        uint64[] memory c = committeeIds();
        for (uint256 i; i < c.length; ++i) assertEq(c[i], signers[i]); // sorted
        for (uint64 id = 1; id <= 12; ++id) {
            bool signer = id == 2 || id == 3 || id == 8 || id == 9 || id == 12;
            assertEq(v(id).seated, signer);
            assertEq(uint8(v(id).status), uint8(Status.Active)); // no jail, no slash
            assertEq(v(id).bond, Sys.BOND);
        }
        assertEq(comm.seatedEpoch(8), e + 1); // not judged for downtime in the halt epoch
        assertEq(comm.currentEpoch(), e); // epoch unchanged
        epoch(); // normal transitions continue
        epoch();
    }

    function test_recover_skipsInactiveAndChecksInput() public {
        uint64 jailed = 9;
        vm.prank(Sys.RANDOM);
        st.slash(jailed, 0, SlashKindT.NoReveal, false);
        vm.prank(Sys.SYSTEM_CALLER);
        comm.recover(100, _ids(2, 3, 8, jailed, 12));
        assertFalse(v(jailed).seated);
        assertEq(committeeIds().length, 4);

        uint64[] memory unsorted = _ids(3, 2, 8, 10, 12);
        vm.prank(Sys.SYSTEM_CALLER);
        vm.expectRevert(SystemCommittee.ErrRecovery.selector);
        comm.recover(100, unsorted);

        vm.prank(Sys.SYSTEM_CALLER);
        vm.expectRevert(SystemCommittee.ErrRecovery.selector);
        comm.recover(100, new uint64[](0));

        vm.expectRevert(SystemBase.ErrNotSystem.selector);
        comm.recover(100, _ids(2, 3, 8, 10, 12));
    }

    /// More signers than seats: the draw takes COMM_SIZE of them, deterministically per halt height.
    function test_recover_drawIsDeterministic() public {
        uint256 n = Sys.COMM_SIZE + 20;
        for (uint256 i = 100; i < 100 + n; ++i) register(i);
        for (uint256 k; k < n / Sys.MAX_ACTIVATIONS_PER_EPOCH + 1; ++k) epoch();
        uint64[] memory signers = new uint64[](n);
        for (uint256 i; i < n; ++i) signers[i] = idOf(100 + i);
        uint256 snap = vm.snapshotState();
        vm.prank(Sys.SYSTEM_CALLER);
        comm.recover(555, signers);
        uint64[] memory a = committeeIds();
        vm.revertToState(snap);
        vm.prank(Sys.SYSTEM_CALLER);
        comm.recover(555, signers);
        uint64[] memory b = committeeIds();
        assertEq(a.length, Sys.COMM_SIZE);
        assertEq(keccak256(abi.encode(a)), keccak256(abi.encode(b)));
    }
}
