// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.39;

import {Base} from "./Base.t.sol";
import {Sys, Status} from "../src/System.sol";
import {SystemFinality} from "../src/SystemFinality.sol";
import {SystemReserve} from "../src/SystemReserve.sol";

contract FinalityTest is Base {
    uint64 constant H = 2 * 300; // checkpoint inside epoch 1 (after one settlement funded the attester pot)
    bytes32 constant HASH = keccak256("block600");

    function setUp() public {
        _genesis(4);
        epoch(); // settle epoch 0: attester budget for epoch 1
        vm.roll(H);
        vm.setBlockhash(H, HASH);
        vm.roll(H + 1);
        vm.prank(Sys.SYSTEM_CALLER);
        fin.openCheckpoint(H);
    }

    function _sig(uint256 i, uint64 h, bytes32 hash) internal view returns (bytes memory) {
        (uint8 vv, bytes32 r, bytes32 s) = vm.sign(DUTY0 + i, fin.digest(h, hash));
        return abi.encodePacked(r, s, vv);
    }

    function _attest(uint256 i) internal {
        fin.attest(idOf(i), H, HASH, _sig(i, H, HASH)); // relayed by anyone
    }

    // A1/A2 (scaled: 4 eligible, final at 3) + INV-FIN-2
    function test_finalAtTwoThirds() public {
        assertEq(fin.checkpoint(H).eligible, 4);
        _attest(0);
        _attest(1);
        assertFalse(fin.checkpoint(H).isFinal);
        assertEq(fin.lastFinal(), 0);
        _attest(2);
        assertTrue(fin.checkpoint(H).isFinal);
        (uint64 h, bytes32 hash) = fin.lastFinalized();
        assertEq(h, H);
        assertEq(hash, HASH);
        _attest(3); // late votes still counted and paid
        assertEq(fin.checkpoint(H).attestCount, 4);
    }

    // A3 and the other checks, in spec order
    function test_attest_checks() public {
        // args are computed first: expectRevert binds to the next external call
        (uint64 id0, uint64 id1) = (idOf(0), idOf(1));
        bytes memory good = _sig(0, H, HASH);
        bytes memory wrongKey = _sig(1, H, HASH);
        bytes32 fork = keccak256("fork");
        bytes memory forkSig = _sig(0, H, fork);
        bytes memory late = _sig(1, H + 300, HASH);
        vm.expectRevert(SystemFinality.ErrBadSig.selector);
        fin.attest(id0, H, HASH, wrongKey);
        vm.expectRevert(SystemFinality.ErrWrongHash.selector);
        fin.attest(id0, H, fork, forkSig);
        fin.attest(id0, H, HASH, good);
        vm.expectRevert(SystemFinality.ErrAlreadyAttested.selector);
        fin.attest(id0, H, HASH, good);
        vm.roll(H + Sys.FIN_INTERVAL + 1);
        vm.expectRevert(SystemFinality.ErrWindowClosed.selector);
        fin.attest(id1, H, HASH, wrongKey);
        vm.expectRevert(SystemFinality.ErrWindowClosed.selector);
        fin.attest(id1, H + 300, HASH, late); // never opened
    }

    function _open(uint64 h) internal {
        vm.roll(h);
        vm.setBlockhash(h, HASH);
        vm.roll(h + 1);
        vm.prank(Sys.SYSTEM_CALLER);
        fin.openCheckpoint(h);
    }

    function test_attest_notEligible() public {
        register(10);
        uint64 cp = H + 300;
        _open(cp);
        vm.prank(Sys.SYSTEM_CALLER);
        comm.onEpochEnd(0); // activates 10 at cp+1, inside cp's window
        (uint64 id0, uint64 id10) = (idOf(0), idOf(10));
        bytes memory s10 = _sig(10, cp, HASH);
        bytes memory s0 = _sig(0, cp, HASH);
        vm.expectRevert(SystemFinality.ErrNotEligible.selector);
        fin.attest(id10, cp, HASH, s10); // activeSince > cp: not in the snapshot
        vm.prank(Sys.RANDOM);
        st.slash(id0, 0, SlashKindT.NoReveal, false); // jailed => not eligible
        vm.expectRevert(SystemFinality.ErrNotEligible.selector);
        fin.attest(id0, cp, HASH, s0);
        _open(cp + 300);
        assertEq(fin.checkpoint(cp + 300).eligible, 4); // 10 in, 0 out
        fin.attest(id10, cp + 300, HASH, _sig(10, cp + 300, HASH));
    }

    // A4: double attestation
    function test_doubleAttest_tombstones() public {
        uint256 r0 = address(res).balance;
        bytes32 other = keccak256("fork");
        fin.reportDoubleAttest(idOf(2), H, HASH, _sig(2, H, HASH), other, _sig(2, H, other));
        assertTrue(v(idOf(2)).tombstoned);
        assertEq(address(res).balance - r0, Sys.BOND);
        assertEq(st.activeCount(), 3);
        uint64 id1 = idOf(1);
        bytes memory a1 = _sig(1, H, HASH);
        bytes memory b1 = _sig(1, H, other);
        bytes memory b0 = _sig(0, H, other);
        vm.expectRevert(SystemFinality.ErrSameHash.selector);
        fin.reportDoubleAttest(id1, H, HASH, a1, HASH, a1);
        vm.expectRevert(SystemFinality.ErrBadSig.selector);
        fin.reportDoubleAttest(id1, H, HASH, a1, other, b0);
        vm.roll(H + Sys.EVIDENCE_MAX_AGE + 1);
        vm.expectRevert(SystemFinality.ErrTooOld.selector);
        fin.reportDoubleAttest(id1, H, HASH, a1, other, b1);
    }

    // ADR-0013: the operator key no longer attests; a rotated-out duty key still answers for its past votes
    function test_dutyKey_onlyAndRotation() public {
        uint64 id0 = idOf(0);
        (uint8 vv, bytes32 r, bytes32 s) = vm.sign(PK0, fin.digest(H, HASH));
        bytes memory opSig = abi.encodePacked(r, s, vv);
        vm.expectRevert(SystemFinality.ErrBadSig.selector);
        fin.attest(id0, H, HASH, opSig);
        bytes memory a = _sig(0, H, HASH);
        bytes memory b = _sig(0, H, keccak256("fork"));
        vm.prank(opAddr(0));
        st.setDuty(vm.addr(0xBEEF), dpop(0xBEEF, opAddr(0))); // rotate after signing at H
        vm.expectRevert(SystemFinality.ErrBadSig.selector);
        fin.attest(id0, H, HASH, a); // old key no longer attests
        fin.reportDoubleAttest(id0, H, HASH, a, keccak256("fork"), b); // but still slashable
        assertEq(uint8(v(id0).status), uint8(Status.Tombstoned));
    }

    function test_malleableSignatureRejected() public {
        (uint8 vv, bytes32 r, bytes32 s) = vm.sign(DUTY0, fin.digest(H, HASH));
        uint256 n = 0xFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFEBAAEDCE6AF48A03BBFD25E8CD0364141;
        bytes memory flipped = abi.encodePacked(r, bytes32(n - uint256(s)), vv == 27 ? uint8(28) : uint8(27));
        uint64 id0 = idOf(0);
        vm.expectRevert(SystemFinality.ErrBadSig.selector);
        fin.attest(id0, H, HASH, flipped);
    }

    function test_garbageSig_unknownId() public {
        vm.expectRevert(SystemFinality.ErrBadSig.selector);
        fin.attest(999, H, HASH, hex"00");
        vm.expectRevert(SystemFinality.ErrBadSig.selector);
        fin.reportDoubleAttest(999, H, HASH, hex"00", keccak256("x"), hex"00");
    }

    // INV-TOKEN-4 (attester side): Σ pay per checkpoint ≤ its budget
    function test_attesterPay_withinBudget() public {
        uint256 budget = fin.checkpoint(H).budget;
        assertGt(budget, 0);
        uint256 before = res.totalAccrued();
        for (uint256 i; i < 4; ++i) _attest(i);
        uint256 paid = res.totalAccrued() - before;
        assertEq(paid, budget / 4 * 4);
        assertLe(paid, budget);
    }

    function test_open_checks() public {
        vm.startPrank(Sys.SYSTEM_CALLER);
        vm.expectRevert(SystemFinality.ErrAlreadyOpen.selector);
        fin.openCheckpoint(H);
        vm.expectRevert(SystemFinality.ErrNotCheckpoint.selector);
        fin.openCheckpoint(H + 1);
        vm.expectRevert(SystemFinality.ErrNoBlockHash.selector);
        fin.openCheckpoint(H + 300); // future
        vm.stopPrank();
    }

    // INV-FIN-5 / A5: no attestations never blocks epochs
    function test_noAttestations_epochsContinue() public {
        for (uint256 i; i < 10; ++i) epoch();
        assertEq(fin.lastFinal(), 0);
        assertEq(comm.currentEpoch(), 11);
    }
}

contract ReserveTest is Base {
    function setUp() public {
        _genesis(4);
    }

    // A2: first release; A3-style exact split with dust in reserve
    function test_firstRelease_split() public {
        uint64[] memory ab = new uint64[](2);
        ab[0] = 3;
        ab[1] = 4; // blocks with signers {1,2}
        uint64[] memory a = new uint64[](3);
        a[0] = 2;
        a[1] = 3;
        a[2] = 4; // blocks with signer {1}
        signBlocks(300); // everyone: 300
        signBlocks(300, ab); // 1,2: +300
        signBlocks(300, a); // 1: +300  => 900 / 600 / 300 / 300
        endEpoch();
        uint256 release = RESERVE_GENESIS * Sys.RELEASE_PPB / 1e9;
        uint256 cPot = release * 70 / 100;
        assertEq(res.accrued(1), cPot * 900 / 2100);
        assertEq(res.accrued(2), cPot * 600 / 2100);
        assertEq(res.accrued(3), cPot * 300 / 2100);
        assertEq(res.totalAccrued(), cPot * 900 / 2100 + cPot * 600 / 2100 + 2 * (cPot * 300 / 2100));
        assertLe(res.totalAccrued(), cPot);
        assertEq(res.attesterRemaining(), release - cPot);
        assertEq(res.perCheckpoint(), (release - cPot) / 6);
    }

    function test_claim() public {
        epoch();
        uint256 amt = res.accrued(1);
        assertGt(amt, 0);
        vm.prank(opAddr(2));
        vm.expectRevert(bytes4(keccak256("ErrNotAuthorized()")));
        res.claim(1);
        vm.prank(opAddr(0));
        res.claim(1);
        assertEq(opAddr(0).balance, amt);
        assertEq(res.accrued(1), 0);
        vm.prank(opAddr(0));
        vm.expectRevert(SystemReserve.ErrNothingToClaim.selector);
        res.claim(1);
        assertGe(address(res).balance, res.totalAccrued()); // INV-TOKEN-2
    }

    function test_allocation_neverExceedsPot() public {
        epoch();
        uint256 aPot = res.attesterRemaining();
        uint256 sum;
        vm.startPrank(Sys.FINALITY);
        for (uint256 i; i < 10; ++i) sum += res.allocateCheckpoint(); // more checkpoints than planned
        vm.stopPrank();
        assertLe(sum, aPot);
    }

    function test_payAttester_cappedAtFree() public {
        vm.prank(Sys.FINALITY);
        res.payAttester(1, type(uint128).max);
        assertEq(res.totalAccrued(), RESERVE_GENESIS);
        assertEq(res.freeReserve(), 0);
    }

    function testFuzz_settle_neverOverpays(uint32 c1, uint32 c2, uint32 c3, uint96 extra) public {
        vm.deal(Sys.RESERVE, RESERVE_GENESIS + extra);
        uint64[] memory ids = new uint64[](3);
        uint32[] memory counts = new uint32[](3);
        (ids[0], ids[1], ids[2]) = (1, 2, 3);
        (counts[0], counts[1], counts[2]) = (c1, c2, c3);
        uint256 free = res.freeReserve();
        vm.prank(Sys.COMMITTEE);
        res.settleEpoch(0, ids, counts);
        uint256 release = free * Sys.RELEASE_PPB / 1e9;
        assertLe(res.totalAccrued(), release * 70 / 100); // INV-TOKEN-3/4
        assertGe(address(res).balance, res.totalAccrued());
    }
}

import {SlashKind as SlashKindT} from "../src/System.sol";
