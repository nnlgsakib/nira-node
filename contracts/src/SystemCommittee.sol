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
    event Evicted(uint32 indexed epoch, uint64 indexed id, uint64 replacement);

    /// Epoch counter of the contracts. Advances only on a successful transition, so a failed
    /// transition extends the epoch instead of desynchronising the contracts.
    uint32 public currentEpoch;
    uint64[] internal committee; // ordered by seatedEpoch asc, then id asc
    mapping(uint64 => uint32) public seatedEpoch;
    uint64[] internal lastRemoved; // removed at the previous transition; may still sign ~2 blocks
    uint32 public lastDrawEpoch;
    bytes32 public lastDrawSeed;
    uint64[] internal lastDrawAdded;
    /// Mid-epoch replacements (evict): seats changed this epoch (shares MAX_CHANGE with the epoch
    /// transition) and replacement draws consumed (seed counter).
    mapping(uint32 => uint256) public evictedIn;
    mapping(uint32 => uint256) public evictDraws;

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
    /// from exported state, after it verified the recovery signatures (more than 2/3 of the Active
    /// pool, more than 1/3 of the committee at the halt). The new committee is drawn from the whole
    /// Active pool with seed = keccak(mix ‖ "RECOVERY" ‖ chainId ‖ haltHeight): a pure function of
    /// the state at the halt, so every node that has any valid set of signatures starts the same
    /// chain (nodes collect votes independently and may hold different subsets). Liveness: a pool no
    /// larger than the committee is seated whole, and more than 2/3 of it signed and runs the
    /// recovered chain; from a larger pool offline members may be drawn, eviction then replaces them
    /// (or, with more than 1/3 of the draw offline, the chain halts and recovers again with a new
    /// seed). Old members not drawn are unseated without penalty; no slash, no jail.
    function recover(uint64 haltHeight) external onlySystem returns (bytes32[] memory, address[] memory) {
        IStaking st = IStaking(Sys.STAKING);
        uint64 last = st.lastId();
        uint64[] memory ids = new uint64[](last);
        for (uint64 i; i < last; ++i) {
            ids[i] = i + 1;
        }
        Status[] memory status = st.statusOf(ids);
        uint64[] memory cand = new uint64[](last);
        uint256 n;
        for (uint256 i; i < last; ++i) {
            if (status[i] == Status.Active) cand[n++] = ids[i];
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
        // seats already replaced this epoch (evict) count against MAX_CHANGE: churn per epoch is unchanged
        uint256 budget = Sys.MAX_CHANGE - evictedIn[e];
        uint256 need = forced.length + rot.length + (Sys.COMM_SIZE - cur.length);
        if (need > budget) need = budget;
        uint64[] memory drawn = _draw(st, e, seed, need);

        // S6 apply under caps
        bool[] memory gone = new bool[](cur.length);
        uint64[] memory removed = new uint64[](forced.length + rot.length);
        uint64[] memory deferred = new uint64[](forced.length);
        uint256 nRemoved;
        uint256 nDeferred;
        (uint256 nForced, uint256 fill, uint256 r) = _caps(cur.length, forced.length, rot.length, drawn.length, budget);
        for (uint256 i; i < forced.length; ++i) {
            if (i < nForced) {
                gone[forced[i]] = true;
                removed[nRemoved++] = cur[forced[i]];
            } else {
                deferred[nDeferred++] = cur[forced[i]]; // stays; removed at a later epoch if still not Active
            }
        }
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

    /// BRIDGE, mid-epoch: replace seated members that missed EVICT_AFTER consecutive blocks
    /// (STAKING.recordSigners reports them). Each is swapped 1:1 for a replacement drawn from the
    /// last draw's ready list with the last draw's seed, so the committee never shrinks and an
    /// attacker who knocks members offline controls only how many draws happen, not which ones.
    /// No replacement found ⇒ the member stays. Evicted members are not jailed (a short outage
    /// costs the seat, nothing else) and not drawn back before the next epoch-end draw (they join
    /// lastRemoved); they are paid at the epoch end for the blocks they signed.
    function evict(uint64[] calldata ids) external onlySystem returns (bytes32[] memory, address[] memory) {
        IStaking st = IStaking(Sys.STAKING);
        uint32 e = currentEpoch;
        uint64[] memory cur = committee;
        uint64[] memory prev = lastRemoved;
        uint64[] memory out = new uint64[](ids.length);
        uint64[] memory added = new uint64[](ids.length);
        uint256 n;
        uint256 used = evictedIn[e];
        for (uint256 i; i < ids.length && used < Sys.MAX_CHANGE; ++i) {
            uint256 pos = _indexOf(cur, ids[i]);
            if (pos == type(uint256).max || _has(out, n, ids[i])) continue;
            uint64 alt = _replacement(st, e, prev, added, n);
            if (alt == 0) break; // pool exhausted: keep the member rather than shrink the committee
            for (uint256 k = pos; k + 1 < cur.length; ++k) cur[k] = cur[k + 1]; // keep seating order
            cur[cur.length - 1] = alt; // newest seat last (seatedEpoch e + 1, like the next draw)
            seatedEpoch[alt] = e + 1; // not judged for downtime in this partial epoch
            (out[n], added[n]) = (ids[i], alt);
            n += 1;
            used += 1;
            emit Evicted(e, ids[i], alt);
        }
        if (n == 0) return st.keysOf(committee);
        assembly ("memory-safe") {
            mstore(out, n)
            mstore(added, n)
        }
        st.setSeated(out, false);
        st.setSeated(added, true);
        committee = cur;
        evictedIn[e] = used;
        for (uint256 i; i < n; ++i) {
            if (!_has(prev, prev.length, out[i])) lastRemoved.push(out[i]); // paid once at the epoch end
        }
        return st.keysOf(cur);
    }

    function _replacement(IStaking st, uint32 e, uint64[] memory prev, uint64[] memory added, uint256 nAdded)
        internal
        returns (uint64)
    {
        uint32 de = lastDrawEpoch;
        uint256 len = st.readyLength(de);
        if (len == 0) return 0;
        uint256 k = evictDraws[e];
        for (uint256 t; t < Sys.EVICT_DRAW_ATTEMPTS; ++t) {
            uint64 v = st.readyAt(de, _uniform(keccak256(abi.encodePacked(lastDrawSeed, "EVICT", block.chainid, e, k)), len));
            k += 1;
            // live (attested in the last or this epoch), drawable, and not already paid as a leaver
            if (
                st.drawable(v) && st.lastAttestEpoch(v) + 1 >= e && !_has(prev, prev.length, v)
                    && !_has(added, nAdded, v)
            ) {
                evictDraws[e] = k;
                return v;
            }
        }
        evictDraws[e] = k;
        return 0;
    }

    function _indexOf(uint64[] memory a, uint64 x) internal pure returns (uint256) {
        for (uint256 i; i < a.length; ++i) {
            if (a[i] == x) return i;
        }
        return type(uint256).max;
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
    /// S6 caps (pure, symbolically checked in test/Caps.t.sol): of `forced` removal candidates the
    /// first `nForced` leave, each only while the committee after it, plus the drawn replacements
    /// that can fill it, stays >= MIN_SIZE (the condition only weakens, so the leavers are a prefix);
    /// `fill` drawn members fill empty seats; `r` rotation members are swapped for drawn ones.
    /// Never more than MAX_CHANGE removals or additions.
    function _caps(uint256 curLen, uint256 forcedLen, uint256 rotLen, uint256 drawnLen, uint256 maxChange)
        internal
        pure
        returns (uint256 nForced, uint256 fill, uint256 r)
    {
        uint256 size = curLen;
        while (
            nForced < forcedLen && nForced < maxChange
                && size - 1 + _min(drawnLen, Sys.COMM_SIZE - size + 1) >= Sys.MIN_SIZE
        ) {
            nForced += 1;
            size -= 1;
        }
        fill = _min3(drawnLen, Sys.COMM_SIZE - size, maxChange);
        r = _min3(rotLen, drawnLen - fill, _min(maxChange - nForced, maxChange - fill));
    }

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
