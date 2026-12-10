// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.39;

import {Base} from "./Base.t.sol";
import {Sys, Status, Validator} from "../src/System.sol";

uint256 constant GEN = 6; // genesis validators (actors 0..5)
uint256 constant ACTORS = 30; // actors 6..29 may register

/// Models the real actors: operators (register, ready, exit, withdraw, unjail, commit, claim),
/// the bridge (signers + epoch ends, with random absentees) and the evidence path.
/// Snapshot fuzzing: every action re-reads state, nothing assumes a fresh chain.
contract Handler is Base {
    uint256 public epochs;

    function _actor(uint256 a) internal pure returns (uint256) {
        return a % ACTORS;
    }

    function h_register(uint256 a) external {
        uint256 i = GEN + a % (ACTORS - GEN);
        address op = opAddr(i);
        if (st.idOfOperator(op) != 0 || op.balance < Sys.BOND) return;
        bytes memory p = pop(consKey(i), "REGISTER", op);
        vm.prank(op);
        st.register{value: Sys.BOND}(consKey(i), p, dutyAddr(i), dpop(DUTY0 + i, op));
    }

    function h_ready(uint256 a) external {
        uint64 id = idOf(_actor(a));
        vm.prank(Sys.FINALITY);
        st.markReady(id); // no-op unless Active and unseated
    }

    function h_exit(uint256 a) external {
        vm.prank(opAddr(_actor(a)));
        try st.requestExit() {} catch {}
    }

    function h_withdraw(uint256 a) external {
        uint64 id = idOf(_actor(a));
        if (id == 0) return;
        Validator memory val = v(id);
        if (val.status == Status.Unbonding && block.number < val.unbondEndHeight) vm.roll(val.unbondEndHeight);
        vm.prank(opAddr(_actor(a)));
        try st.withdraw() {} catch {}
    }

    function h_unjail(uint256 a) external {
        uint64 id = idOf(_actor(a));
        if (id == 0) return;
        Validator memory val = v(id);
        if (val.status != Status.Jailed) return;
        uint256 topUp = Sys.BOND - val.bond;
        if (opAddr(_actor(a)).balance < topUp) return;
        vm.prank(opAddr(_actor(a)));
        try st.unjail{value: topUp}() {} catch {}
    }

    function h_commit(uint256 a, bytes32 c) external {
        vm.prank(dutyAddr(_actor(a)));
        try rnd.commit(c) {} catch {} // never revealed: exercises the NoReveal slash
    }

    function h_claim(uint256 a) external {
        uint64 id = idOf(_actor(a));
        vm.prank(opAddr(_actor(a)));
        try res.claim(id) {} catch {}
    }

    function h_evidence(uint256 a) external {
        address[] memory off = new address[](1);
        off[0] = st.consAddr(consKey(_actor(a)));
        vm.prank(Sys.SYSTEM_CALLER);
        st.applyEvidence(off);
    }

    function h_epoch(uint256 absentMask) external {
        uint64[] memory ids = committeeIds();
        uint64[] memory skip = new uint64[](ids.length);
        uint256 n;
        for (uint256 i; i < ids.length; ++i) {
            if ((absentMask >> (i % 256)) & 7 == 0) skip[n++] = ids[i]; // ~1/8 absent
        }
        assembly {
            mstore(skip, n)
        }
        signBlocks(10, skip);
        endEpoch();
        ++epochs;
    }
}

contract InvariantTest is Base {
    Handler internal h;
    uint256 internal total0;

    function setUp() public {
        _genesis(GEN);
        for (uint256 i; i < ACTORS; ++i) vm.deal(opAddr(i), 2 * Sys.BOND);
        total0 = _total();
        h = new Handler();
        targetContract(address(h));
    }

    function _total() internal view returns (uint256 t) {
        t = Sys.STAKING.balance + Sys.RESERVE.balance;
        for (uint256 i; i < ACTORS; ++i) t += opAddr(i).balance;
    }

    // INV-TOKEN-1 (contract-level): coins only move between the reserve, staking and holders
    function invariant_TOKEN1_noMintNoBurn() public view {
        assertEq(_total(), total0);
    }

    // INV-TOKEN-2
    function invariant_TOKEN2_reserveSolvent() public view {
        uint256 sum;
        for (uint64 id = 1; id <= st.lastId(); ++id) sum += res.accrued(id);
        assertEq(res.totalAccrued(), sum);
        assertGe(Sys.RESERVE.balance, res.totalAccrued());
    }

    // INV-STAKE-1, -2, -4, -6
    function invariant_STAKE_accounting() public view {
        uint256 bonds;
        uint256 active;
        for (uint64 id = 1; id <= st.lastId(); ++id) {
            Validator memory val = v(id);
            if (val.status != Status.Withdrawn) bonds += val.bond;
            if (val.status == Status.Active) ++active;
            if (val.status == Status.Pending || val.status == Status.Active) assertEq(val.bond, Sys.BOND, "INV-STAKE-2");
            if (val.tombstoned) assertTrue(val.status != Status.Pending && val.status != Status.Active, "INV-STAKE-4");
        }
        assertEq(Sys.STAKING.balance, bonds, "INV-STAKE-1");
        assertEq(st.activeCount(), active, "INV-STAKE-6");
    }

    // INV-COMM-1, -2, -3
    function invariant_COMM_shape() public view {
        uint64[] memory ids = committeeIds();
        assertLe(ids.length, Sys.COMM_SIZE, "INV-COMM-1");
        assertGe(ids.length, Sys.MIN_SIZE, "INV-COMM-2");
        uint256 seated;
        for (uint256 i; i < ids.length; ++i) {
            assertTrue(v(ids[i]).seated, "INV-COMM-3 seated");
            for (uint256 j; j < i; ++j) {
                assertTrue(ids[i] != ids[j], "INV-COMM-3 dup");
            }
        }
        for (uint64 id = 1; id <= st.lastId(); ++id) {
            if (v(id).seated) ++seated;
        }
        assertEq(seated, ids.length, "INV-COMM-3 iff");
    }

    function afterInvariant() external view {
        assertGt(h.epochs(), 0); // the run did reach epoch transitions
    }
}
