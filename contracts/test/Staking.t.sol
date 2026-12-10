// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.39;

import {Base} from "./Base.t.sol";
import {Sys, Status, SystemBase, Validator} from "../src/System.sol";
import {SystemStaking} from "../src/SystemStaking.sol";

contract StakingTest is Base {
    function setUp() public {
        _genesis(4);
    }

    // A1
    function test_register_activatesNextEpoch() public {
        uint64 id = register(10);
        assertEq(uint8(v(id).status), uint8(Status.Pending));
        assertEq(v(id).activationEpoch, 1);
        assertEq(address(st).balance, 5 * Sys.BOND);
        epoch();
        assertEq(uint8(v(id).status), uint8(Status.Active));
        assertEq(v(id).activeSince, block.number);
        assertEq(st.activeCount(), 5);
    }

    // A2: each of C1–C5
    function test_register_C1_wrongBond() public {
        address op = opAddr(10);
        vm.deal(op, Sys.BOND);
        vm.prank(op);
        vm.expectRevert(SystemStaking.ErrWrongBond.selector);
        st.register{value: Sys.BOND - 1}(consKey(10), pop(consKey(10), "REGISTER", op), dutyAddr(10), dpop(DUTY0 + 10, op));
    }

    function test_register_C2_operatorExists() public {
        address op = opAddr(0);
        vm.deal(op, Sys.BOND);
        vm.prank(op);
        vm.expectRevert(SystemStaking.ErrOperatorExists.selector);
        st.register{value: Sys.BOND}(consKey(10), pop(consKey(10), "REGISTER", op), dutyAddr(10), dpop(DUTY0 + 10, op));
    }

    function test_register_C3_badKey() public {
        address op = opAddr(10);
        vm.deal(op, Sys.BOND);
        vm.prank(op);
        vm.expectRevert(SystemStaking.ErrBadKey.selector);
        st.register{value: Sys.BOND}(bytes32(0), "", dutyAddr(10), dpop(DUTY0 + 10, op));
    }

    function test_register_C4_keyUsed() public {
        address op = opAddr(10);
        vm.deal(op, Sys.BOND);
        vm.prank(op);
        vm.expectRevert(SystemStaking.ErrKeyUsed.selector);
        st.register{value: Sys.BOND}(consKey(0), pop(consKey(0), "REGISTER", op), dutyAddr(10), dpop(DUTY0 + 10, op));
    }

    function test_register_C5_badPoP_otherOperator() public {
        // front-running a victim's key needs the victim's PoP over the attacker's address
        address op = opAddr(10);
        vm.deal(op, Sys.BOND);
        vm.prank(op);
        vm.expectRevert(SystemStaking.ErrBadPoP.selector);
        st.register{value: Sys.BOND}(consKey(10), pop(consKey(10), "REGISTER", opAddr(11)), dutyAddr(10), dpop(DUTY0 + 10, op));
    }

    function test_register_C5_noPrecompile() public {
        vm.etch(Sys.ED25519, "");
        address op = opAddr(10);
        vm.deal(op, Sys.BOND);
        vm.prank(op);
        vm.expectRevert(SystemStaking.ErrBadPoP.selector);
        st.register{value: Sys.BOND}(consKey(10), pop(consKey(10), "REGISTER", op), dutyAddr(10), dpop(DUTY0 + 10, op));
    }

    // A3: readiness comes from attestations (FINALITY -> markReady); idempotent per draw epoch
    function test_markReady_onceAndOnlyWhenDrawable() public {
        register(10);
        uint64 id10 = idOf(10);
        ready(10); // Pending: ignored
        assertEq(st.readyLength(comm.currentEpoch() + 1), 0);
        epoch();
        ready(10);
        ready(10);
        assertEq(st.readyLength(comm.currentEpoch() + 1), 1);
        ready(0); // seated genesis member: ignored
        assertEq(st.readyLength(comm.currentEpoch() + 1), 1);
        vm.prank(opAddr(10));
        vm.expectRevert(SystemBase.ErrNotAuthorized.selector);
        st.markReady(id10);
    }

    // ADR-0013 duty address rules
    function test_duty_bindingRules() public {
        address op = opAddr(10);
        vm.deal(op, 3 * Sys.BOND);
        bytes memory p = pop(consKey(10), "REGISTER", op);
        vm.startPrank(op);
        vm.expectRevert(SystemStaking.ErrBadDuty.selector);
        st.register{value: Sys.BOND}(consKey(10), p, address(0), "");
        vm.expectRevert(SystemStaking.ErrBadDuty.selector);
        st.register{value: Sys.BOND}(consKey(10), p, op, dpop(PK0 + 10, op)); // operator key must stay off the node
        vm.expectRevert(SystemStaking.ErrBadDuty.selector);
        st.register{value: Sys.BOND}(consKey(10), p, dutyAddr(0), dpop(DUTY0, op)); // taken
        vm.expectRevert(SystemStaking.ErrBadDuty.selector);
        st.register{value: Sys.BOND}(consKey(10), p, opAddr(0), dpop(PK0, op)); // another operator
        st.register{value: Sys.BOND}(consKey(10), p, dutyAddr(10), dpop(DUTY0 + 10, op));
        uint64 id = st.idOfOperator(op);
        assertEq(st.idOfDuty(dutyAddr(10)), id);
        // rotate: old address retired at this height, still attributable for earlier heights
        vm.roll(block.number + 5);
        st.setDuty(dutyAddr(11), dpop(DUTY0 + 11, op));
        vm.stopPrank();
        assertEq(st.idOfDuty(dutyAddr(10)), 0);
        assertEq(st.idOfDuty(dutyAddr(11)), id);
        assertEq(st.dutyOf(dutyAddr(10), uint64(block.number - 1)), id);
        assertEq(st.dutyOf(dutyAddr(10), uint64(block.number)), 0);
        assertEq(st.dutyOf(dutyAddr(11), uint64(block.number)), id);
        assertEq(st.dutyOf(dutyAddr(11), uint64(block.number - 1)), 0); // not before it was bound
        vm.prank(opAddr(10));
        vm.expectRevert(SystemStaking.ErrBadDuty.selector);
        st.setDuty(dutyAddr(10), dpop(DUTY0 + 10, opAddr(10))); // never reused
        // the duty key's proof names the operator: one made for another operator does not bind
        vm.prank(opAddr(10));
        vm.expectRevert(SystemStaking.ErrBadDuty.selector);
        st.setDuty(dutyAddr(12), dpop(DUTY0 + 12, opAddr(0)));
        vm.prank(opAddr(10));
        vm.expectRevert(SystemStaking.ErrBadDuty.selector);
        st.setDuty(dutyAddr(12), hex"00");
    }

    // Duty unjail only when the bond is full (slash-free jail); otherwise the operator tops up
    function test_unjailByDuty() public {
        uint64 id1 = idOf(1);
        uint64[] memory skip = new uint64[](1);
        skip[0] = id1;
        signBlocks(10, skip);
        endEpoch(); // downtime jail, 0 % slash
        assertEq(uint8(v(id1).status), uint8(Status.Jailed));
        vm.prank(dutyAddr(1));
        vm.expectRevert(SystemStaking.ErrStillJailed.selector);
        st.unjailByDuty();
        for (uint256 k; k < Sys.JAIL_EPOCHS; ++k) epoch();
        vm.prank(opAddr(1));
        vm.expectRevert(SystemStaking.ErrNotValidator.selector);
        st.unjailByDuty(); // operator is not the duty key
        vm.prank(dutyAddr(1));
        st.unjailByDuty();
        assertEq(uint8(v(id1).status), uint8(Status.Active));
    }

    // A4 and the exit path
    function test_exit_unbond_withdraw() public {
        uint64 id = register(10);
        epoch();
        vm.prank(opAddr(10));
        st.requestExit();
        assertEq(st.activeCount(), 4);
        epoch();
        assertEq(uint8(v(id).status), uint8(Status.Unbonding));
        vm.prank(opAddr(10));
        vm.expectRevert(SystemStaking.ErrStillUnbonding.selector);
        st.withdraw();
        vm.roll(v(id).unbondEndHeight);
        uint256 before = opAddr(10).balance;
        vm.prank(opAddr(10));
        st.withdraw();
        assertEq(opAddr(10).balance - before, Sys.BOND);
        assertEq(uint8(v(id).status), uint8(Status.Withdrawn));
        vm.prank(opAddr(10));
        vm.expectRevert(SystemStaking.ErrNotUnbonding.selector);
        st.withdraw();
    }

    function test_requestExit_checks() public {
        uint64 id = register(10);
        vm.prank(opAddr(10));
        st.requestExit(); // Pending may exit
        vm.prank(opAddr(10));
        vm.expectRevert(SystemStaking.ErrCannotExit.selector);
        st.requestExit();
        epoch();
        assertEq(uint8(v(id).status), uint8(Status.Unbonding)); // never activated
        assertEq(st.activeCount(), 4);
    }

    function test_seatedExit_waitsForUnseat() public {
        uint64 id = idOf(0);
        vm.prank(opAddr(0));
        st.requestExit();
        register(10);
        epoch(); // id 10 activates; seated exiting member removed only if committee stays >= MIN_SIZE (4)
        assertEq(uint8(v(id).status), uint8(Status.Exiting));
        assertTrue(v(id).seated);
        ready(10);
        epoch(); // 10 joins? it was ready for this draw only if signalled in the previous epoch
        epoch();
        assertFalse(v(id).seated);
        epoch();
        assertEq(uint8(v(id).status), uint8(Status.Unbonding));
    }

    // A5: evidence during unbonding still slashes 100%
    function test_unbonding_evidence_tombstones() public {
        uint64 id = register(10);
        epoch();
        vm.prank(opAddr(10));
        st.requestExit();
        epoch();
        uint256 r0 = address(res).balance;
        address[] memory off = new address[](1);
        off[0] = st.consAddr(consKey(10));
        vm.prank(Sys.SYSTEM_CALLER);
        st.applyEvidence(off);
        assertEq(v(id).bond, 0);
        assertTrue(v(id).tombstoned);
        assertEq(address(res).balance - r0, Sys.BOND);
        vm.roll(v(id).unbondEndHeight);
        uint256 b0 = opAddr(10).balance;
        vm.prank(opAddr(10));
        st.withdraw();
        assertEq(opAddr(10).balance, b0); // gets 0
    }

    // A6: downtime jails and removes from committee
    function test_downtime_jailsAndUnseats() public {
        for (uint256 i = 10; i < 13; ++i) register(i);
        epoch();
        for (uint256 i = 10; i < 13; ++i) ready(i);
        epoch(); // all three drawn? pool of 3 for 0 vacancies: rotation needs replacements, may seat some
        uint64[] memory ids = committeeIds();
        uint64 lazy = ids[0];
        signBlocks(4); // lazy signs 4 of 10 = 40%
        signBlocks(6, one(lazy));
        endEpoch();
        assertEq(uint8(v(lazy).status), uint8(Status.Jailed));
        assertEq(v(lazy).bond, Sys.BOND); // 0% downtime slash
        assertFalse(v(lazy).seated);
        assertEq(v(lazy).jailedUntilEpoch, comm.currentEpoch() - 1 + Sys.JAIL_EPOCHS);
    }

    // A7: rotated key, evidence on old key
    function test_rotateKey_oldKeyStillSlashes() public {
        uint64 id = register(10);
        bytes32 k2 = keccak256("new");
        vm.prank(opAddr(10));
        st.rotateKey(k2, pop(k2, "ROTATE", opAddr(10)));
        assertEq(v(id).consPubKey, k2);
        address[] memory off = new address[](1);
        off[0] = st.consAddr(consKey(10));
        vm.prank(Sys.SYSTEM_CALLER);
        st.applyEvidence(off);
        assertTrue(v(id).tombstoned);
    }

    function test_rotateKey_checks() public {
        bytes32 k2 = keccak256("new");
        vm.prank(opAddr(0)); // seated
        vm.expectRevert(SystemStaking.ErrSeated.selector);
        st.rotateKey(k2, pop(k2, "ROTATE", opAddr(0)));
        register(10);
        vm.startPrank(opAddr(10));
        vm.expectRevert(SystemStaking.ErrKeyUsed.selector);
        st.rotateKey(consKey(1), "");
        vm.expectRevert(SystemStaking.ErrBadPoP.selector);
        st.rotateKey(k2, pop(k2, "REGISTER", opAddr(10))); // domain-separated tag
        st.rotateKey(k2, pop(k2, "ROTATE", opAddr(10)));
        bytes32 k3 = keccak256("third");
        vm.expectRevert(SystemStaking.ErrCooldown.selector);
        st.rotateKey(k3, pop(k3, "ROTATE", opAddr(10)));
        vm.stopPrank();
        vm.prank(opAddr(10));
        st.requestExit();
        vm.prank(opAddr(10));
        vm.expectRevert(SystemStaking.ErrCannotRotate.selector);
        st.rotateKey(k3, pop(k3, "ROTATE", opAddr(10)));
    }

    // A8: partial slash, top-up unjail
    function test_unjail_topUp() public {
        uint64 id = idOf(1);
        vm.prank(Sys.RANDOM);
        st.slash(id, Sys.NO_REVEAL_SLASH_PPM, SlashKindNoReveal(), false);
        assertEq(uint8(v(id).status), uint8(Status.Jailed));
        assertEq(v(id).bond, Sys.BOND - 1_000 ether);
        vm.deal(opAddr(1), 1_000 ether);
        vm.prank(opAddr(1));
        vm.expectRevert(SystemStaking.ErrStillJailed.selector);
        st.unjail{value: 1_000 ether}();
        for (uint256 i; i < Sys.JAIL_EPOCHS; ++i) epoch();
        vm.deal(opAddr(1), 2_000 ether);
        vm.prank(opAddr(1));
        vm.expectRevert(SystemStaking.ErrWrongTopUp.selector);
        st.unjail{value: 999 ether}();
        vm.prank(opAddr(1));
        st.unjail{value: 1_000 ether}();
        assertEq(uint8(v(id).status), uint8(Status.Active));
        assertEq(v(id).bond, Sys.BOND);
        vm.prank(opAddr(1));
        vm.expectRevert(SystemStaking.ErrNotJailed.selector);
        st.unjail();
    }

    // INV-BRIDGE-3 / authorization
    function test_systemEntryPoints_onlySystem() public {
        vm.expectRevert(SystemBase.ErrNotSystem.selector);
        st.recordSigners(1, new address[](0), new address[](0));
        vm.expectRevert(SystemBase.ErrNotSystem.selector);
        st.applyEvidence(new address[](0));
        vm.expectRevert(SystemBase.ErrNotSystem.selector);
        comm.onEpochEnd(0);
        vm.expectRevert(SystemBase.ErrNotSystem.selector);
        fin.openCheckpoint(300);
        vm.expectRevert(SystemBase.ErrNotAuthorized.selector);
        st.slash(1, Sys.PPM, SlashKindNoReveal(), true);
        vm.expectRevert(SystemBase.ErrNotAuthorized.selector);
        st.setSeated(one(1), false);
        vm.expectRevert(SystemBase.ErrNotAuthorized.selector);
        st.onEpochEndStake(0, new uint64[](0));
    }

    function test_genesis_once() public {
        vm.prank(Sys.SYSTEM_CALLER);
        vm.expectRevert(SystemCommitteeErrGenesis());
        comm.initGenesis(new address[](1), new bytes32[](1), new address[](1));
    }

    function test_genesisGuards_direct() public {
        vm.startPrank(Sys.COMMITTEE);
        vm.expectRevert(SystemStaking.ErrGenesis.selector);
        st.genesisRegister(new address[](0), new bytes32[](0), new address[](0));
        vm.expectRevert(bytes4(keccak256("ErrGenesis()")));
        rnd.initGenesis(bytes32(uint256(1)));
        vm.stopPrank();
        assertFalse(rnd.hasCommitted(1, 1));
        assertEq(rnd.committerCount(1), 0);
        assertFalse(fin.hasAttested(300, 1));
        register(10);
        (uint256 act, uint256 ex) = st.queueLengths();
        assertEq(act, 1);
        assertEq(ex, 0);
    }

    function test_activationQueue_bounded() public {
        for (uint256 i; i < 150; ++i) register(100 + i);
        epoch();
        assertEq(st.activeCount(), 4 + 100);
        epoch();
        assertEq(st.activeCount(), 4 + 150);
    }

    function test_evidence_unknownAndRepeated() public {
        address[] memory off = new address[](2);
        off[0] = address(0xdead);
        off[1] = st.consAddr(consKey(2));
        vm.startPrank(Sys.SYSTEM_CALLER);
        st.applyEvidence(off);
        uint256 r = address(res).balance;
        st.applyEvidence(off); // idempotent on tombstoned
        vm.stopPrank();
        assertEq(address(res).balance, r);
        assertEq(st.activeCount(), 3);
    }

    function SlashKindNoReveal() internal pure returns (SlashKindT) {
        return SlashKindT.NoReveal;
    }

    function SystemCommitteeErrGenesis() internal pure returns (bytes4) {
        return bytes4(keccak256("ErrGenesis()"));
    }
}

import {SlashKind as SlashKindT} from "../src/System.sol";

contract ExplorerViewTest is Base {
    function test_getValidators_paging() public {
        _genesis(4);
        (uint64[] memory ids, Validator[] memory v,) = st.getValidators(0, 10);
        assertEq(ids.length, 4);
        assertEq(ids[0], 1);
        assertEq(v[3].operator, st.getValidator(4).operator);
        (ids,,) = st.getValidators(3, 1);
        assertEq(ids.length, 1);
        assertEq(ids[0], 3);
        (ids,,) = st.getValidators(5, 10);
        assertEq(ids.length, 0);
        uint64[] memory q = new uint64[](2);
        q[0] = 1;
        q[1] = 99;
        assertEq(res.accruedOf(q).length, 2);
    }
}
