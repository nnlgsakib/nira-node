// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.39;

import {Sys, Status, SystemBase, IStaking, ICommittee, IRandom, IReserve} from "./System.sol";

/// @title COMM — committee and epoch transition (docs/spec/committee.md)
/// The bridge (x/sysvalset) calls onEpochEnd at the last block of each epoch and turns the returned
/// keys into CometBFT validator updates (power 1). Any revert rolls the whole transition back.
contract SystemCommittee is SystemBase, ICommittee {
    error ErrGenesis();
    error ErrRecovery();

    event CommitteeChanged(uint32 indexed epoch, uint64[] added, uint64[] removed, uint64[] deferred);
    event CommitteeUnderfilled(uint32 indexed epoch, uint256 size, uint256 wanted);
    event Recovered(uint32 indexed epoch, uint64 haltHeight, bytes32 seed, uint64[] seated);

    /// Epoch counter of the contracts. Advances only on a successful transition, so a failed
    /// transition extends the epoch instead of desynchronising the contracts.
    uint32 public currentEpoch;
    uint64[] internal committee; // ordered by seatedEpoch asc, then id asc
    mapping(uint64 => uint32) public seatedEpoch;
    uint64[] internal lastRemoved; // removed at the previous transition; may still sign ~2 blocks
    uint32 public lastDrawEpoch;
    bytes32 public lastDrawSeed;
    uint64[] internal lastDrawAdded;

    /// Genesis: registers the genesis validators (bonds pre-funded on STAKING) and seats them.
    function initGenesis(address[] calldata ops, bytes32[] calldata keys, address[] calldata duties)
        external
        onlySystem
        returns (bytes32[] memory, address[] memory)
    {
        if (committee.length != 0 || ops.length == 0 || ops.length > Sys.COMM_SIZE) revert ErrGenesis();
        uint64[] memory ids = IStaking(Sys.STAKING).genesisRegister(ops, keys, duties);
        committee = ids;
        IRandom(Sys.RANDOM).initGenesis(keccak256(abi.encodePacked("GENESIS", block.chainid)));
        return IStaking(Sys.STAKING).keysOf(ids);
    }

    /// Halt recovery (docs/spec/finality.md §5). Called once by the bridge at InitChain of a restart
    /// from exported state, after it verified duty-key signatures from more than 2/3 of the Active
    /// pool over the recovery digest. The committee is redrawn from those signers only (they proved
    /// they are online), with seed = keccak(mix ‖ "RECOVERY" ‖ chainId ‖ haltHeight). Members who
    /// did not sign are unseated without penalty; no slash, no jail. signers: ascending ids.
    function recover(uint64 haltHeight, uint64[] calldata signers)
        external
        onlySystem
        returns (bytes32[] memory, address[] memory)
    {
        IStaking st = IStaking(Sys.STAKING);
        Status[] memory status = st.statusOf(signers);
        uint64[] memory cand = new uint64[](signers.length);
        uint256 n;
        for (uint256 i; i < signers.length; ++i) {
            if (i > 0 && signers[i] <= signers[i - 1]) revert ErrRecovery(); // unique, ascending
            if (status[i] == Status.Active) cand[n++] = signers[i];
        }
        if (n == 0) revert ErrRecovery();
        bytes32 seed = keccak256(abi.encodePacked(IRandom(Sys.RANDOM).mix(), "RECOVERY", block.chainid, haltHeight));
        uint256 size = _min(n, Sys.COMM_SIZE);
        for (uint256 i; i < size; ++i) {
            uint256 j = i + _uniform(keccak256(abi.encodePacked(seed, i)), n - i); // partial Fisher-Yates
            (cand[i], cand[j]) = (cand[j], cand[i]);
        }
        uint64[] memory next = _sortedPrefix(cand, size);

        uint32 e = currentEpoch;
        uint64[] memory old = committee;
        uint64[] memory prev = lastRemoved;
        // members leaving now, plus the previous transition's leavers: still paid for blocks they
        // signed this epoch (_settle), each id once and never if seated again
        uint64[] memory removed = new uint64[](old.length + prev.length);
        uint256 nr;
        for (uint256 i; i < old.length + prev.length; ++i) {
            uint64 id = i < old.length ? old[i] : prev[i - old.length];
            if (!_has(next, next.length, id) && !_has(removed, nr, id)) removed[nr++] = id;
        }
        assembly ("memory-safe") {
            mstore(removed, nr)
        }
        st.setSeated(old, false);
        st.setSeated(next, true);
        for (uint256 i; i < next.length; ++i) {
            seatedEpoch[next[i]] = e + 1; // not judged for downtime in the epoch of the halt
        }
        committee = next;
        lastRemoved = removed;
        emit CommitteeChanged(e, next, removed, new uint64[](0));
        emit Recovered(e, haltHeight, seed, next);
        return st.keysOf(next);
    }

    /// @dev The epoch argument from the bridge is advisory; the contracts use currentEpoch.
    function onEpochEnd(uint64) external onlySystem returns (bytes32[] memory, address[] memory) {
        uint32 e = currentEpoch;
        IStaking st = IStaking(Sys.STAKING);
        uint64[] memory cur = committee;

        _settle(st, e, cur); // S1 rewards before membership changes
        st.onEpochEndStake(e, _fullEpochMembers(cur, e)); // S2 downtime, activations, exits
        bytes32 seed = IRandom(Sys.RANDOM).finalizeSeed(e); // S3 (penalises missing reveals)

        // S4 removal candidates
        (uint256[] memory forced, uint256[] memory rot) = _candidates(st.statusOf(cur));

        // S5 draw (never more than MAX_CHANGE can be added, so never draw more)
        uint256 need = forced.length + rot.length + (Sys.COMM_SIZE - cur.length);
        if (need > Sys.MAX_CHANGE) need = Sys.MAX_CHANGE;
        uint64[] memory drawn = _draw(st, e, seed, need);

        // S6 apply under caps
        bool[] memory gone = new bool[](cur.length);
        uint64[] memory removed = new uint64[](forced.length + rot.length);
        uint64[] memory deferred = new uint64[](forced.length);
        uint256 nRemoved;
        uint256 nDeferred;
        uint256 size = cur.length;
        for (uint256 i; i < forced.length; ++i) {
            // size after this removal plus the drawn replacements that can fill it must stay >= MIN_SIZE
            if (nRemoved < Sys.MAX_CHANGE && size - 1 + _min(drawn.length, Sys.COMM_SIZE - size + 1) >= Sys.MIN_SIZE) {
                gone[forced[i]] = true;
                removed[nRemoved++] = cur[forced[i]];
                size -= 1;
            } else {
                deferred[nDeferred++] = cur[forced[i]]; // stays; removed at a later epoch if still not Active
            }
        }
        uint256 fill = _min3(drawn.length, Sys.COMM_SIZE - size, Sys.MAX_CHANGE);
        uint256 r = _min3(rot.length, drawn.length - fill, _min(Sys.MAX_CHANGE - nRemoved, Sys.MAX_CHANGE - fill));
        for (uint256 i; i < r; ++i) {
            gone[rot[i]] = true;
            removed[nRemoved++] = cur[rot[i]];
        }
        uint64[] memory added = _sortedPrefix(drawn, fill + r);
        assembly ("memory-safe") {
            mstore(removed, nRemoved)
            mstore(deferred, nDeferred)
        }

        uint64[] memory next = new uint64[](cur.length - nRemoved + added.length);
        uint256 k;
        for (uint256 i; i < cur.length; ++i) {
            if (!gone[i]) next[k++] = cur[i];
        }
        for (uint256 i; i < added.length; ++i) {
            next[k++] = added[i];
            seatedEpoch[added[i]] = e + 1;
        }
        st.setSeated(removed, false);
        st.setSeated(added, true);
        committee = next;
        lastRemoved = removed;

        // S7
        lastDrawEpoch = e;
        lastDrawSeed = seed;
        lastDrawAdded = added;
        currentEpoch = e + 1;
        emit CommitteeChanged(e, added, removed, deferred);
        if (next.length < Sys.COMM_SIZE) emit CommitteeUnderfilled(e, next.length, Sys.COMM_SIZE);

        // S8 keys for the bridge (validated there: V1–V4)
        return st.keysOf(next);
    }

    // ------------------------------------------------------------------ views

    function getCommittee() external view returns (uint64[] memory ids, bytes32[] memory keys) {
        ids = committee;
        (keys,) = IStaking(Sys.STAKING).keysOf(ids);
    }

    function committeeSize() external view returns (uint256) {
        return committee.length;
    }

    function lastDraw() external view returns (uint32 epoch, bytes32 seed, uint64[] memory added) {
        return (lastDrawEpoch, lastDrawSeed, lastDrawAdded);
    }

    // ------------------------------------------------------------------ internal

    function _settle(IStaking st, uint32 e, uint64[] memory cur) internal {
        uint64[] memory prev = lastRemoved;
        uint64[] memory ids = new uint64[](cur.length + prev.length);
        uint32[] memory counts = new uint32[](ids.length);
        for (uint256 i; i < ids.length; ++i) {
            ids[i] = i < cur.length ? cur[i] : prev[i - cur.length];
            counts[i] = st.signedIn(ids[i], e);
        }
        IReserve(Sys.RESERVE).settleEpoch(e, ids, counts);
    }

    function _fullEpochMembers(uint64[] memory cur, uint32 e) internal view returns (uint64[] memory out) {
        out = new uint64[](cur.length);
        uint256 n;
        for (uint256 i; i < cur.length; ++i) {
            if (seatedEpoch[cur[i]] <= e) out[n++] = cur[i];
        }
        assembly ("memory-safe") {
            mstore(out, n)
        }
    }

    /// forced: indices of non-Active members, priority Tombstoned, Jailed, Exiting, other; each in
    /// committee order. rot: indices of the ROTATION longest-seated Active members.
    function _candidates(Status[] memory s) internal pure returns (uint256[] memory forced, uint256[] memory rot) {
        forced = new uint256[](s.length);
        rot = new uint256[](Sys.ROTATION);
        uint256 nf;
        uint256 nr;
        Status[3] memory order = [Status.Tombstoned, Status.Jailed, Status.Exiting];
        for (uint256 p; p < 4; ++p) {
            for (uint256 i; i < s.length; ++i) {
                if (s[i] == Status.Active) continue;
                bool hit = p < 3
                    ? s[i] == order[p]
                    : (s[i] != Status.Tombstoned && s[i] != Status.Jailed && s[i] != Status.Exiting);
                if (hit) forced[nf++] = i;
            }
        }
        for (uint256 i; i < s.length && nr < Sys.ROTATION; ++i) {
            if (s[i] == Status.Active) rot[nr++] = i;
        }
        assembly ("memory-safe") {
            mstore(forced, nf)
            mstore(rot, nr)
        }
    }

    /// Lazy swap table for the partial Fisher-Yates: swapped positions of readyList[e] live in
    /// memory (≤ MAX_DRAW_ATTEMPTS entries), the list itself is never copied (spec §12 gas).
    struct Swaps {
        IStaking st;
        uint32 e;
        uint256[] idx;
        uint64[] val;
        uint256 n;
    }

    function _draw(IStaking st, uint32 e, bytes32 seed, uint256 need) internal view returns (uint64[] memory drawn) {
        Swaps memory sw = Swaps(st, e, new uint256[](Sys.MAX_DRAW_ATTEMPTS), new uint64[](Sys.MAX_DRAW_ATTEMPTS), 0);
        uint256 n = st.readyLength(e);
        drawn = new uint64[](need);
        uint256 nd;
        for (uint256 i; nd < need && i < n && i < Sys.MAX_DRAW_ATTEMPTS; ++i) {
            uint256 j = i + _uniform(keccak256(abi.encodePacked(seed, "COMMITTEE", block.chainid, e, i)), n - i);
            uint64 v = _get(sw, j);
            if (j != i) {
                // position i is never read again; only j needs the old cand[i]
                sw.idx[sw.n] = j;
                sw.val[sw.n] = _get(sw, i);
                sw.n += 1;
            }
            if (st.drawable(v)) drawn[nd++] = v;
        }
        assembly ("memory-safe") {
            mstore(drawn, nd)
        }
    }

    function _get(Swaps memory sw, uint256 pos) internal view returns (uint64) {
        for (uint256 k = sw.n; k > 0; --k) {
            if (sw.idx[k - 1] == pos) return sw.val[k - 1]; // latest write wins
        }
        return sw.st.readyAt(sw.e, pos);
    }

    /// Uniform integer in [0, n) from a hash, by rejection sampling (no modulo bias).
    function _uniform(bytes32 x, uint256 n) internal pure returns (uint256) {
        uint256 rem = (type(uint256).max % n + 1) % n; // 2^256 mod n
        uint256 y = uint256(x);
        while (rem != 0 && y > type(uint256).max - rem) {
            y = uint256(keccak256(abi.encode(y)));
        }
        return y % n;
    }

    function _sortedPrefix(uint64[] memory a, uint256 len) internal pure returns (uint64[] memory out) {
        out = new uint64[](len);
        for (uint256 i; i < len; ++i) {
            uint64 x = a[i];
            uint256 j = i;
            while (j > 0 && out[j - 1] > x) {
                out[j] = out[j - 1];
                --j;
            }
            out[j] = x;
        }
    }

    function _has(uint64[] memory a, uint256 len, uint64 x) internal pure returns (bool) {
        for (uint256 i; i < len; ++i) {
            if (a[i] == x) return true;
        }
        return false;
    }

    function _min(uint256 a, uint256 b) internal pure returns (uint256) {
        return a < b ? a : b;
    }

    function _min3(uint256 a, uint256 b, uint256 c) internal pure returns (uint256) {
        return _min(_min(a, b), c);
    }
}
