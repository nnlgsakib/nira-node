// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.39;

import {Base} from "./Base.t.sol";
import {Sys, Status} from "../src/System.sol";
import {SystemBase} from "../src/System.sol";

/// Mid-epoch replacement of seated members that stopped signing (COMMITTEE.evict).
contract EvictTest is Base {
    uint256 constant GEN = 4;
    uint256 constant EXTRA = Sys.MAX_CHANGE + 5; // the draw seats MAX_CHANGE, 5 stay ready and unseated

    function setUp() public {
        _genesis(GEN);
        for (uint256 i; i < EXTRA; ++i) register(GEN + i);
        epoch(); // activations
        for (uint256 i; i < EXTRA; ++i) ready(GEN + i); // readyList[2]
        epoch(); // end of epoch 1
        epoch(); // end of epoch 2: draw from readyList[2] fills MAX_CHANGE seats
        for (uint256 i; i < EXTRA; ++i) ready(GEN + i); // still attesting this epoch
    }

    function _record(uint64[] memory absentIds) internal returns (uint64[] memory due) {
        (uint64[] memory ids, bytes32[] memory keys) = comm.getCommittee();
        address[] memory signers = new address[](ids.length);
        address[] memory absent = new address[](absentIds.length);
        uint256 n;
        for (uint256 i; i < ids.length; ++i) {
            bool a;
            for (uint256 k; k < absentIds.length; ++k) {
                if (absentIds[k] == ids[i]) (a, absent[k]) = (true, st.consAddr(keys[i]));
            }
            if (!a) signers[n++] = st.consAddr(keys[i]);
        }
        assembly {
            mstore(signers, n)
        }
        vm.prank(Sys.SYSTEM_CALLER);
        return st.recordSigners(uint64(block.number), signers, absent);
    }

    function _miss(uint64 id, uint256 blocks) internal returns (uint64[] memory due) {
        for (uint256 b; b < blocks; ++b) {
            vm.roll(block.number + 1);
            due = _record(one(id));
        }
    }

    function _seatedCount() internal view returns (uint256 n) {
        for (uint64 id = 1; id <= GEN + EXTRA; ++id) {
            if (v(id).seated) n++;
        }
    }

    function test_evict_afterStreak_replacedOneForOne() public {
        signBlocks(1);
        uint64 x = 1;
        uint256 size = committeeIds().length;
        assertEq(_miss(x, Sys.EVICT_AFTER - 1).length, 0); // not yet
        uint64[] memory due = _miss(x, 1);
        assertEq(due.length, 1);
        assertEq(due[0], x);

        vm.prank(Sys.SYSTEM_CALLER);
        (bytes32[] memory keys,) = comm.evict(due);
        uint64[] memory c = committeeIds();
        assertEq(c.length, size); // never shrinks
        assertEq(keys.length, size);
        assertFalse(v(x).seated);
        assertEq(uint8(v(x).status), uint8(Status.Active)); // no jail
        assertEq(v(x).bond, Sys.BOND); // no slash
        uint64 alt = c[c.length - 1]; // newest seat last
        assertTrue(v(alt).seated);
        assertGt(alt, GEN); // drawn from the ready pool
        assertEq(comm.seatedEpoch(alt), comm.currentEpoch() + 1); // not judged for downtime this epoch
        assertEq(comm.evictedIn(comm.currentEpoch()), 1);
        assertEq(_seatedCount(), size);

        // a missed streak restarts from seating: the replacement is not due immediately
        assertEq(_record(one(alt)).length, 0);
        // the transition still works, and the evicted member is not jailed for downtime
        endEpoch();
        assertEq(uint8(v(x).status), uint8(Status.Active));
    }

    function test_evict_signingResetsStreak() public {
        signBlocks(1);
        _miss(1, Sys.EVICT_AFTER - 1);
        vm.roll(block.number + 1);
        _record(new uint64[](0)); // signs once
        assertEq(_miss(1, Sys.EVICT_AFTER - 1).length, 0);
    }

    function test_evict_noReplacement_keepsMember() public {
        // k members go silent together; only 5 ready validators are unseated, so the rest must stay
        signBlocks(1);
        uint64[] memory c = committeeIds();
        uint256 k = c.length < 7 ? c.length : 7;
        uint64[] memory gone = new uint64[](k);
        for (uint256 i; i < k; ++i) gone[i] = c[i];
        uint64[] memory due;
        for (uint256 b; b < Sys.EVICT_AFTER; ++b) {
            vm.roll(block.number + 1);
            due = _record(gone);
        }
        assertEq(due.length, k);
        vm.prank(Sys.SYSTEM_CALLER);
        comm.evict(due);
        assertEq(committeeIds().length, c.length); // never shrinks
        uint256 still;
        for (uint256 i; i < k; ++i) {
            if (v(gone[i]).seated) still++;
        }
        uint256 replaced = k - still;
        assertLe(replaced, 5); // only the unseated ready validators can replace
        assertLe(replaced, Sys.MAX_CHANGE); // and never more than the epoch budget
        assertGt(replaced, 0);
        assertEq(comm.evictedIn(comm.currentEpoch()), replaced);
    }

    function test_evict_sharesEpochBudget() public {
        signBlocks(1);
        uint64[] memory due = _miss(1, Sys.EVICT_AFTER);
        vm.prank(Sys.SYSTEM_CALLER);
        comm.evict(due);
        uint256 used = comm.evictedIn(comm.currentEpoch());
        assertEq(used, 1);
        for (uint256 i; i < EXTRA; ++i) ready(GEN + i);
        endEpoch();
        (,, uint64[] memory added) = comm.lastDraw();
        assertLe(added.length + used, Sys.MAX_CHANGE); // evictions + transition within MAX_CHANGE
    }

    /// An evicted member is not drawn back in the same epoch (it stays in lastRemoved until the
    /// transition), even though it is live, Active, unseated and on the eviction list: no seat flapping.
    function test_evict_evictedNotRedrawnSameEpoch() public {
        signBlocks(1);
        uint64[] memory c = committeeIds();
        uint64 x = c[c.length - 1]; // drawn from the ready list, so on the list replacement draws read
        assertGt(x, GEN);
        uint64[] memory due = _miss(x, Sys.EVICT_AFTER);
        vm.prank(Sys.SYSTEM_CALLER);
        comm.evict(due);
        assertFalse(v(x).seated);
        uint64 alt = committeeIds()[c.length - 1];
        // every other unseated validator leaves: x is the only drawable one left
        for (uint256 i; i < EXTRA; ++i) {
            uint64 id = idOf(GEN + i);
            if (id != x && !v(id).seated) {
                vm.prank(opAddr(GEN + i));
                st.requestExit();
            }
        }
        // many more silent members, each eviction attempt makes EVICT_DRAW_ATTEMPTS fresh draws
        c = committeeIds();
        for (uint256 i; i < c.length && i < 6 && comm.evictedIn(comm.currentEpoch()) < Sys.MAX_CHANGE; ++i) {
            if (c[i] == alt) continue;
            due = _miss(c[i], Sys.EVICT_AFTER);
            vm.prank(Sys.SYSTEM_CALLER);
            comm.evict(due);
            assertFalse(v(x).seated);
            assertTrue(v(c[i]).seated); // no replacement: the member stays
        }
        assertGt(comm.evictDraws(comm.currentEpoch()), Sys.EVICT_DRAW_ATTEMPTS * 3); // x was surely hit
    }

    function test_evict_onlySystem() public {
        vm.expectRevert(SystemBase.ErrNotSystem.selector);
        comm.evict(one(1));
    }

    function test_evict_ignoresUnseatedAndUnknown() public {
        uint64 unseated;
        for (uint64 id = 1; id <= GEN + EXTRA && unseated == 0; ++id) {
            if (!v(id).seated) unseated = id;
        }
        assertGt(unseated, 0);
        vm.prank(Sys.SYSTEM_CALLER);
        comm.evict(one(unseated));
        assertEq(comm.evictedIn(comm.currentEpoch()), 0);
        vm.prank(Sys.SYSTEM_CALLER);
        comm.evict(one(999));
        assertEq(comm.evictedIn(comm.currentEpoch()), 0);
    }
}
