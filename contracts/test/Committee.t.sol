// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.39;

import {Base} from "./Base.t.sol";
import {Sys, Status} from "../src/System.sol";
import {SystemCommittee} from "../src/SystemCommittee.sol";

contract UniformHarness is SystemCommittee {
    function uniform(bytes32 x, uint256 n) external pure returns (uint256) {
        return _uniform(x, n);
    }
}

contract CommitteeTest is Base {
    function _setupPool(uint256 gen, uint256 extra) internal {
        _genesis(gen);
        for (uint256 i; i < extra; ++i) register(gen + i);
        epoch(); // activations (≤ 100 per epoch)
        for (uint256 i; i < extra; ++i) ready(gen + i); // readyList[2]
        epoch(); // end of epoch 1: readyList[1] empty, nothing changes
    }

    function _keySetDiff(bytes32[] memory a, bytes32[] memory b) internal pure returns (uint256 n) {
        for (uint256 i; i < a.length; ++i) {
            bool found;
            for (uint256 j; j < b.length && !found; ++j) {
                found = a[i] == b[j];
            }
            if (!found) ++n;
        }
    }

    // A1 + INV-COMM-5 + INV-COMM-7
    function test_rotation_25() public {
        _setupPool(100, 100);
        (, bytes32[] memory before) = comm.getCommittee();
        (bytes32[] memory keys,) = epoch(); // end of epoch 2: draws from readyList[2]
        assertEq(keys.length, 100);
        assertEq(_keySetDiff(before, keys), 25, "removed");
        assertEq(_keySetDiff(keys, before), 25, "added");
        uint64[] memory ids = committeeIds();
        for (uint256 i; i < 75; ++i) {
            assertEq(ids[i], uint64(26 + i)); // longest-seated 1..25 rotated out, order kept
        }
        for (uint256 i = 75; i < 100; ++i) {
            assertGt(ids[i], 100); // drawn from the ready pool only
            assertTrue(v(ids[i]).seated);
            assertEq(comm.seatedEpoch(ids[i]), 3);
            if (i > 75) assertGt(ids[i], ids[i - 1]); // sorted by id within the same seatedEpoch
        }
        for (uint64 id = 1; id <= 25; ++id) {
            assertFalse(v(id).seated);
        }
    }

    // A2: 40 jailed, cap 33, 7 deferred
    function test_massJailing_capped() public {
        _genesis(100);
        uint64[] memory lazy = new uint64[](40);
        for (uint256 i; i < 40; ++i) lazy[i] = uint64(i + 1);
        signBlocks(10, lazy);
        (bytes32[] memory before) = _keys();
        (bytes32[] memory keys,) = endEpoch();
        assertEq(keys.length, 67);
        assertEq(_keySetDiff(before, keys), 33);
        assertEq(st.activeCount(), 60);
        for (uint64 id = 34; id <= 40; ++id) {
            assertTrue(v(id).seated, "deferred stays");
            assertEq(uint8(v(id).status), uint8(Status.Jailed));
        }
        epoch();
        assertEq(comm.committeeSize(), 60, "deferred removed next epoch");
    }

    // A4: empty ready list => no rotation; forced removals respect min_size
    function test_emptyReadyList_noRotation() public {
        _genesis(10);
        (bytes32[] memory before) = _keys();
        (bytes32[] memory keys,) = epoch();
        assertEq(_keySetDiff(before, keys), 0);
        uint64[] memory lazy = new uint64[](8);
        for (uint256 i; i < 8; ++i) lazy[i] = uint64(i + 1);
        signBlocks(10, lazy);
        endEpoch();
        assertEq(comm.committeeSize(), 4); // 6 removed, 2 deferred at MIN_SIZE
    }

    function test_underfilled_growsFromPool() public {
        _setupPool(4, 50);
        signBlocks(10);
        vm.roll(block.number + Sys.EPOCH_LENGTH);
        vm.expectEmit(true, false, false, true, Sys.COMMITTEE);
        emit SystemCommittee.CommitteeUnderfilled(2, 4 + 33, 100);
        vm.prank(Sys.SYSTEM_CALLER);
        comm.onEpochEnd(0);
        assertEq(comm.committeeSize(), 37); // additions capped at 33 (spec A3 superseded by INV-COMM-4)
    }

    // INV-COMM-6: pure function of state + seed
    function test_deterministic() public {
        _setupPool(100, 100);
        uint256 snap = vm.snapshotState();
        (bytes32[] memory a,) = epoch();
        vm.revertToState(snap);
        (bytes32[] memory b,) = epoch();
        assertEq(keccak256(abi.encode(a)), keccak256(abi.encode(b)));
    }

    // Worst case gas for the epoch call must stay under P-BRIDGE-epoch_gas
    function test_gas_worstCaseEpoch() public {
        _genesis(100);
        for (uint256 i; i < 300; ++i) register(100 + i);
        epoch();
        epoch();
        for (uint256 i; i < 100; ++i) {
            bytes32 c = keccak256(abi.encode(i)); // 100 commitments that will never be revealed
            vm.prank(dutyAddr(i));
            rnd.commit(c);
        }
        epoch(); // 300 active
        for (uint256 i; i < 300; ++i) ready(100 + i);
        for (uint256 i; i < 100; ++i) register(400 + i); // full activation batch
        for (uint256 i; i < 100; ++i) {
            vm.prank(opAddr(100 + i));
            st.requestExit(); // 100 exits (ready but now Exiting: draws must skip them)
        }
        uint64[] memory lazy = new uint64[](40);
        for (uint256 i; i < 40; ++i) lazy[i] = uint64(i + 1);
        signBlocks(10, lazy);
        vm.roll(block.number + Sys.EPOCH_LENGTH);
        _coolAll(); // each system call is its own transaction: every slot starts cold
        vm.prank(Sys.SYSTEM_CALLER);
        uint256 g = gasleft();
        comm.onEpochEnd(0);
        g -= gasleft();
        emit log_named_uint("epoch transition gas", g);
        assertLt(g, 30_000_000);
    }

    function test_gas_recordSigners150() public {
        _genesis(100);
        address[] memory s = new address[](150);
        for (uint256 i; i < 100; ++i) s[i] = st.consAddr(consKey(i));
        for (uint256 i = 100; i < 150; ++i) s[i] = address(uint160(i));
        vm.startPrank(Sys.SYSTEM_CALLER);
        st.recordSigners(1, s, new address[](0));
        _coolAll();
        uint256 g = gasleft();
        st.recordSigners(2, s, new address[](0));
        g -= gasleft();
        vm.stopPrank();
        emit log_named_uint("recordSigners gas", g);
        assertLt(g, 3_000_000);
    }

    // A6: draw index is uniform (chi-square, df = 9, p = 0.001 => 27.88)
    function test_uniform_chiSquare() public {
        UniformHarness h = new UniformHarness();
        uint256 n = 10;
        uint256 samples = 10_000;
        uint256[] memory hits = new uint256[](n);
        for (uint256 i; i < samples; ++i) {
            hits[h.uniform(keccak256(abi.encode(i)), n)]++;
        }
        uint256 exp = samples / n;
        uint256 chi100;
        for (uint256 i; i < n; ++i) {
            uint256 d = hits[i] > exp ? hits[i] - exp : exp - hits[i];
            chi100 += d * d * 100 / exp;
        }
        assertLt(chi100, 2788);
    }

    function testFuzz_uniform_inRange(bytes32 x, uint256 n) public {
        n = bound(n, 1, type(uint256).max);
        UniformHarness h = new UniformHarness();
        assertLt(h.uniform(x, n), n);
    }

    function _coolAll() internal {
        vm.cool(Sys.STAKING);
        vm.cool(Sys.COMMITTEE);
        vm.cool(Sys.RANDOM);
        vm.cool(Sys.RESERVE);
        vm.cool(Sys.FINALITY);
    }

    function _keys() internal view returns (bytes32[] memory k) {
        (, k) = comm.getCommittee();
    }
}

contract RandomTest is Base {
    bytes32 constant SECRET = keccak256("s");

    function setUp() public {
        _genesis(4);
    }

    function _commit(uint256 i, bytes32 secret) internal {
        uint32 e = comm.currentEpoch() + 1;
        bytes32 c = keccak256(abi.encodePacked(secret, idOf(i), e));
        vm.prank(dutyAddr(i));
        rnd.commit(c);
    }

    function _reveal(uint256 i, bytes32 secret) internal {
        vm.prank(dutyAddr(i));
        rnd.reveal(secret);
    }

    // A1
    function test_commitReveal_noPenalty() public {
        _commit(0, SECRET);
        epoch();
        bytes32 m0 = rnd.mix();
        _reveal(0, SECRET);
        assertEq(rnd.mix(), m0 ^ keccak256(abi.encodePacked(SECRET, uint64(1))));
        epoch();
        assertEq(uint8(v(idOf(0)).status), uint8(Status.Active));
        assertEq(v(idOf(0)).bond, Sys.BOND);
    }

    // A2 + INV-RAND-5
    function test_noReveal_slashedAndJailed() public {
        _commit(1, SECRET);
        epoch();
        epoch();
        assertEq(uint8(v(idOf(1)).status), uint8(Status.Jailed));
        assertEq(v(idOf(1)).bond, Sys.BOND - 1_000 ether);
    }

    // A3 + INV-RAND-2/3
    function test_reveal_checks() public {
        vm.prank(dutyAddr(0));
        vm.expectRevert(bytes4(keccak256("ErrNoCommit()")));
        rnd.reveal(SECRET);
        _commit(0, SECRET);
        vm.prank(dutyAddr(0));
        vm.expectRevert(bytes4(keccak256("ErrAlreadyCommitted()")));
        rnd.commit(bytes32(uint256(1)));
        epoch();
        vm.prank(dutyAddr(0));
        vm.expectRevert(bytes4(keccak256("ErrBadReveal()")));
        rnd.reveal(keccak256("wrong"));
        _reveal(0, SECRET);
        vm.prank(dutyAddr(0));
        vm.expectRevert(bytes4(keccak256("ErrAlreadyRevealed()")));
        rnd.reveal(SECRET);
    }

    // A4 + INV-RAND-4
    function test_mix_orderIndependent() public {
        for (uint256 i; i < 3; ++i) _commit(i, keccak256(abi.encode(i)));
        epoch();
        uint256 snap = vm.snapshotState();
        for (uint256 i; i < 3; ++i) _reveal(i, keccak256(abi.encode(i)));
        bytes32 a = rnd.mix();
        vm.revertToState(snap);
        for (uint256 i = 3; i > 0; --i) _reveal(i - 1, keccak256(abi.encode(i - 1)));
        assertEq(rnd.mix(), a);
    }

    // A5
    function test_commit_notSeated() public {
        register(10);
        vm.prank(dutyAddr(10));
        vm.expectRevert(bytes4(keccak256("ErrNotSeated()")));
        rnd.commit(bytes32(uint256(1)));
        vm.prank(dutyAddr(0));
        vm.expectRevert(bytes4(keccak256("ErrZeroCommit()")));
        rnd.commit(0);
    }

    function test_seed_changesWithoutReveals() public {
        epoch();
        (, bytes32 s1,) = comm.lastDraw();
        epoch();
        (, bytes32 s2,) = comm.lastDraw();
        assertTrue(s1 != s2);
    }

    // INV-RAND-1: the draw at the end of e reads readyList[e], closed at the end of e-1
    function test_readyListClosedBeforeReveals() public {
        register(10);
        epoch();
        ready(10); // epoch 1 -> readyList[2]
        assertEq(st.readyLength(1), 0);
        assertEq(st.readyLength(2), 1);
    }
}
