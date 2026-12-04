// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.39;

import {Base} from "./Base.t.sol";
import {Sys, Status} from "../src/System.sol";
import {SystemStaking} from "../src/SystemStaking.sol";

/// Q18: Active validators that stop attesting are jailed (no slash), so they stop diluting the
/// checkpoint quorum. Applies only while finality works (a checkpoint in the window was finalized).
contract InactivityTest is Base {
    bytes32 constant HASH = keccak256("cp");

    function setUp() public {
        _genesis(5); // ids 1..5; id 5 (index 4) never attests
        epoch(); // epoch 1 starts; settles epoch 0 (attester budget)
    }

    /// Opens a checkpoint inside the current epoch and lets validators `from`..`to` attest.
    function _checkpoint(uint256 from, uint256 to) internal {
        uint64 h = uint64(block.number) + Sys.FIN_INTERVAL - (uint64(block.number) % Sys.FIN_INTERVAL);
        vm.roll(h);
        vm.setBlockhash(h, HASH);
        vm.roll(h + 1);
        vm.prank(Sys.SYSTEM_CALLER);
        fin.openCheckpoint(h);
        for (uint256 i = from; i <= to; ++i) {
            (uint8 vv, bytes32 r, bytes32 s) = vm.sign(DUTY0 + i, fin.digest(h, HASH));
            fin.attest(idOf(i), h, HASH, abi.encodePacked(r, s, vv));
        }
    }

    function test_silentValidatorJailedAfterWindow() public {
        uint64 silent = idOf(4);
        _checkpoint(0, 3); // epoch 1: 4 of 5 attest => final
        epoch(); // end of epoch 1: window {0,1} includes genesis epoch => not yet
        assertEq(uint8(v(silent).status), uint8(Status.Active));
        _checkpoint(0, 3); // epoch 2
        uint32 active = st.activeCount();
        epoch(); // end of epoch 2: window {1,2}, no attestation => jailed
        assertEq(uint8(v(silent).status), uint8(Status.Jailed));
        assertEq(v(silent).bond, Sys.BOND); // no slash
        assertEq(st.activeCount(), active - 1); // out of the quorum denominator
        assertEq(uint8(v(idOf(0)).status), uint8(Status.Active)); // attesters untouched
        // node comes back: unjail by duty after the jail period, like downtime
        for (uint256 k; k < Sys.JAIL_EPOCHS; ++k) epoch();
        vm.prank(dutyAddr(4));
        st.unjailByDuty();
        assertEq(uint8(v(silent).status), uint8(Status.Active));
    }

    /// No finalized checkpoint in the window (systemic failure): nobody is jailed.
    function test_noFinality_noJailing() public {
        _checkpoint(0, 1); // 2 of 5: not final
        epoch();
        _checkpoint(0, 1);
        epoch();
        epoch();
        for (uint256 i; i < 5; ++i) assertEq(uint8(v(idOf(i)).status), uint8(Status.Active));
    }

    function test_reportInactive_checks() public {
        _checkpoint(0, 3);
        epoch();
        _checkpoint(0, 3);
        (uint64 a, uint64 b) = (idOf(0), idOf(4)); // before expectRevert: it applies to the next call
        vm.expectRevert(SystemStaking.ErrNotInactive.selector);
        st.reportInactive(a); // attested
        vm.expectRevert(SystemStaking.ErrNotInactive.selector);
        st.reportInactive(b); // completed window {0,1} still includes the genesis epoch
    }

    /// Pools above INACTIVITY_SCAN are swept over several epochs; anyone can jail earlier.
    function test_sweepIsBounded_reportJailsEarly() public {
        uint256 n = Sys.INACTIVITY_SCAN + 40;
        for (uint256 i = 10; i < 10 + n; ++i) register(i); // ids 6..
        // no finalized checkpoint yet: the sweep is a no-op while everyone activates (≤ 100 per
        // epoch) and the newcomers' windows complete
        for (uint256 k; k < 6; ++k) epoch();
        assertEq(st.inactivityCursor(), 0);
        // finality is working (simulated: the silent newcomers make a real 2/3 impossible here)
        vm.store(Sys.FINALITY, bytes32(uint256(2)), bytes32(uint256(block.number - 1)));
        epoch(); // one sweep: ids 1..256
        assertEq(st.inactivityCursor(), Sys.INACTIVITY_SCAN);
        uint64 last = st.lastId();
        uint256 jailed;
        for (uint64 id = 6; id <= last; ++id) {
            if (v(id).status == Status.Jailed) jailed++;
        }
        assertGt(jailed, 0);
        assertLe(jailed, Sys.INACTIVITY_SCAN);
        uint64 missed;
        for (uint64 id = last; id >= 6; --id) {
            if (v(id).status == Status.Active) {
                missed = id;
                break;
            }
        }
        assertGt(missed, 0);
        st.reportInactive(missed); // permissionless, normal tx
        assertEq(uint8(v(missed).status), uint8(Status.Jailed));
        assertEq(v(missed).bond, Sys.BOND);
    }
}
