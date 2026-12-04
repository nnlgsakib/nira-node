// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.39;

import {Test} from "forge-std/Test.sol";
import {Sys} from "../src/System.sol";
import {SystemCommittee} from "../src/SystemCommittee.sol";

contract CapsHarness is SystemCommittee {
    function caps(uint256 c, uint256 f, uint256 r, uint256 d, uint256 m)
        external
        pure
        returns (uint256, uint256, uint256)
    {
        return _caps(c, f, r, d, m);
    }

    function uniform(bytes32 x, uint256 n) external pure returns (uint256) {
        return _uniform(x, n);
    }
}

/// Symbolic checks (halmos: `halmos --contract CapsCheck`); also run as fuzz tests by forge
/// (`check_` functions are not picked up by forge, so `testFuzz_` wrappers call them).
contract CapsCheck is Test {
    CapsHarness h = new CapsHarness();

    /// INV-COMM-2/3/4 on the real S6 arithmetic, for every input the S4/S5 steps can produce:
    /// forced + rot ⊆ committee (disjoint), drawn ≤ need, budget = MAX_CHANGE − seats already
    /// replaced this epoch by evict (so evictions + transition ≤ MAX_CHANGE per epoch).
    function check_caps(uint256 cur, uint256 nf, uint256 nr, uint256 nd, uint256 used) public view {
        vm.assume(cur >= 1 && cur <= Sys.COMM_SIZE && used <= Sys.MAX_CHANGE);
        vm.assume(nf <= cur && nr <= Sys.ROTATION && nf + nr <= cur);
        uint256 budget = Sys.MAX_CHANGE - used;
        uint256 need = nf + nr + (Sys.COMM_SIZE - cur);
        if (need > budget) need = budget;
        vm.assume(nd <= need);

        (uint256 f, uint256 fill, uint256 r) = h.caps(cur, nf, nr, nd, budget);
        uint256 next = cur - f - r + fill + r;
        assert(f <= nf && r <= nr); // only candidates leave
        assert(used + f + r <= Sys.MAX_CHANGE); // INV-COMM-4: removals per epoch, evictions included
        assert(used + fill + r <= Sys.MAX_CHANGE && fill + r <= nd); // additions per epoch, only drawn ones
        assert(next <= Sys.COMM_SIZE); // INV-COMM-3: never above size
        assert(next >= (cur < Sys.MIN_SIZE ? cur : Sys.MIN_SIZE)); // INV-COMM-2: never below min (or shrinks further)
        if (f > 0) assert(next >= Sys.MIN_SIZE); // a forced removal happens only if the result stays >= min
    }

    /// _uniform returns a value in [0, n) for every seed and n ≥ 1.
    function check_uniform(bytes32 x, uint256 n) public view {
        vm.assume(n >= 1);
        assert(h.uniform(x, n) < n);
    }

    function testFuzz_caps(uint256 cur, uint256 nf, uint256 nr, uint256 nd, uint256 used) public view {
        used = bound(used, 0, Sys.MAX_CHANGE);
        cur = bound(cur, 1, Sys.COMM_SIZE);
        nf = bound(nf, 0, cur);
        nr = bound(nr, 0, cur - nf < Sys.ROTATION ? cur - nf : Sys.ROTATION);
        uint256 need = nf + nr + (Sys.COMM_SIZE - cur);
        uint256 budget = Sys.MAX_CHANGE - used;
        nd = bound(nd, 0, need > budget ? budget : need);
        check_caps(cur, nf, nr, nd, used);
    }

    function testFuzz_uniform(bytes32 x, uint256 n) public view {
        check_uniform(x, bound(n, 1, type(uint256).max));
    }
}
