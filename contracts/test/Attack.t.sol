// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.39;

import {Base} from "./Base.t.sol";
import {Sys} from "../src/System.sol";
import {SystemStaking} from "../src/SystemStaking.sol";
import {SystemFinality} from "../src/SystemFinality.sol";

/// Pre-launch attack regressions (docs/security/contracts-review.md). Each worked before the fix.
contract AttackTest is Base {
    function setUp() public {
        _genesis(4);
    }

    function _sigBy(uint256 pk, uint64 h, bytes32 hash) internal view returns (bytes memory) {
        (uint8 vv, bytes32 r, bytes32 s) = vm.sign(pk, fin.digest(h, hash));
        return abi.encodePacked(r, s, vv);
    }

    // A1: signatures made before the duty key was bound do not count
    function test_A1_preBindEvidence() public {
        uint64 h = 2 * uint64(Sys.FIN_INTERVAL); // a checkpoint height, signed before binding
        bytes memory a = _sigBy(DUTY0 + 5, h, keccak256("a"));
        bytes memory b = _sigBy(DUTY0 + 5, h, keccak256("b"));
        vm.roll(h + 1);
        uint64 id = register(5); // bound at h + 1
        vm.roll(h + 2);
        vm.expectRevert(SystemFinality.ErrBadSig.selector);
        fin.reportDoubleAttest(id, h, keccak256("a"), a, keccak256("b"), b);
        assertFalse(v(id).tombstoned);
    }

    // A1b: evidence only for a past checkpoint height (not future, not between checkpoints)
    function test_A1b_evidenceHeight() public {
        uint64 id = idOf(0);
        uint64 cp = uint64(Sys.FIN_INTERVAL);
        vm.roll(cp + 1);
        uint64[3] memory bad = [cp + 1, 2 * cp, 0]; // not a checkpoint, future, zero
        for (uint256 i; i < 3; ++i) {
            bytes memory a = _sigBy(DUTY0, bad[i], keccak256("a"));
            bytes memory b = _sigBy(DUTY0, bad[i], keccak256("b"));
            vm.expectRevert(SystemFinality.ErrNotCheckpoint.selector);
            fin.reportDoubleAttest(id, bad[i], keccak256("a"), a, keccak256("b"), b);
        }
        // a real double attestation at a past checkpoint still tombstones
        fin.reportDoubleAttest(id, cp, keccak256("a"), _sigBy(DUTY0, cp, keccak256("a")), keccak256("b"), _sigBy(DUTY0, cp, keccak256("b")));
        assertTrue(v(id).tombstoned);
    }

    // A2: a validator cannot take a victim's duty key (front-running register): it holds no proof
    function test_A2_frontRunRegister() public {
        address victim = opAddr(5);
        bytes memory victimProof = dpop(DUTY0 + 5, victim); // seen in the mempool
        vm.prank(opAddr(0));
        vm.expectRevert(SystemStaking.ErrBadDuty.selector);
        st.setDuty(dutyAddr(5), victimProof);
        register(5); // the victim's tx goes through
        assertEq(st.idOfDuty(dutyAddr(5)), idOf(5));
    }

    // A3: binding someone's operator address as a duty needs that address's key
    function test_A3_blockOperatorAddress() public {
        vm.prank(opAddr(0));
        vm.expectRevert(SystemStaking.ErrBadDuty.selector);
        st.setDuty(opAddr(6), hex"");
        register(6);
        assertGt(idOf(6), 0);
    }

    // Same vector as duty/signer_test.go TestDutyPoP: Go and the contract sign the same bytes
    function test_dutyDigestVector() public {
        vm.chainId(9988992);
        assertEq(
            st.dutyDigest(0x66b6FC32A97885f4A09467A60F0d6D01e496fF6a),
            0xec1a1494557fae0790fe8096a5d89a017b24855faef2c5b3405007e1a012626d
        );
    }
}
