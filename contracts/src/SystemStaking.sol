// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.39;

import {ReentrancyGuardTransient} from "@openzeppelin/contracts/utils/ReentrancyGuardTransient.sol";
import {ECDSA} from "@openzeppelin/contracts/utils/cryptography/ECDSA.sol";
import {Sys, Status, SlashKind, Validator, SystemBase, IStaking, IEd25519, IFinality} from "./System.sol";

/// @title STAKE — validator registry (docs/spec/staking.md)
/// Fixed bond, equal power, no delegation. Funds: balance == Σ bonds of non-withdrawn validators.
contract SystemStaking is SystemBase, ReentrancyGuardTransient, IStaking {
    error ErrWrongBond();
    error ErrOperatorExists();
    error ErrBadKey();
    error ErrKeyUsed();
    error ErrBadPoP();
    error ErrNotValidator();
    error ErrBadDuty();
    error ErrCannotExit();
    error ErrNotUnbonding();
    error ErrStillUnbonding();
    error ErrCannotRotate();
    error ErrSeated();
    error ErrCooldown();
    error ErrNotJailed();
    error ErrStillJailed();
    error ErrWrongTopUp();
    error ErrTransfer();
    error ErrGenesis();
    error ErrNotInactive();

    event Registered(uint64 indexed id, address indexed operator, bytes32 consPubKey, uint32 activationEpoch);
    event Activated(uint64 indexed id);
    event Ready(uint64 indexed id, uint32 drawEpoch);
    event DutyChanged(uint64 indexed id, address duty);
    event ExitRequested(uint64 indexed id, uint32 epoch);
    event Unbonding(uint64 indexed id, uint64 unbondEndHeight);
    event Withdrawn(uint64 indexed id, uint256 amount);
    event KeyRotated(uint64 indexed id, bytes32 newKey);
    event Jailed(uint64 indexed id, uint32 untilEpoch);
    event Unjailed(uint64 indexed id);
    event Slashed(uint64 indexed id, SlashKind kind, uint256 amount, bool tombstone);

    uint64 public lastId;
    uint32 public activeCount;
    mapping(uint64 => Validator) internal validators;
    mapping(address => uint64) public idOfOperator;
    mapping(bytes32 => uint64) public keyOwner; // never deleted (INV-STAKE-3)
    mapping(address => uint64) public idOfConsAddr; // consensus address -> id; never deleted
    mapping(address => uint64) public dutyOwner; // duty address -> id; never deleted, never reused
    mapping(address => uint64) public dutyRetiredAt; // height a duty address stopped being current (0 = current)
    mapping(address => uint64) public dutyBoundAt; // height a duty address was bound (its signatures count from here)
    mapping(uint32 => uint64[]) internal readyList; // draw epoch -> ids
    mapping(uint32 => uint32) public epochBlocks; // blocks recorded per epoch (downtime base)
    mapping(uint64 => uint32) public lastAttestEpoch; // epoch of the last accepted attestation (inactivity rule)
    uint64 public inactivityCursor; // last id checked by the epoch-end inactivity sweep

    // FIFO queues with head cursors; processed in bounded batches at epoch end.
    uint64[] internal activationQueue;
    uint256 public activationHead;
    uint64[] internal exitQueue;
    uint256 public exitHead;

    // ------------------------------------------------------------------ operator ops

    /// duty: the node's duty address (no funds needed); it sends the zero-fee duty txs.
    /// dutyPop: the duty key's signature over dutyDigest(operator), so no one binds a key they do not hold.
    function register(bytes32 consPubKey, bytes calldata pop, address duty, bytes calldata dutyPop) external payable {
        if (msg.value != Sys.BOND) revert ErrWrongBond(); // C1
        if (idOfOperator[msg.sender] != 0 || dutyOwner[msg.sender] != 0) revert ErrOperatorExists(); // C2
        if (consPubKey == bytes32(0)) revert ErrBadKey(); // C3 (point validity checked by C5)
        if (keyOwner[consPubKey] != 0) revert ErrKeyUsed(); // C4
        _checkPoP(consPubKey, "REGISTER", pop); // C5
        _checkDutyPoP(duty, dutyPop); // C6
        uint32 e = _epoch();
        uint64 id = ++lastId; // E1
        Validator storage v = validators[id];
        v.operator = msg.sender;
        v.consPubKey = consPubKey;
        v.bond = uint96(msg.value);
        v.status = Status.Pending;
        v.activationEpoch = e + 1;
        idOfOperator[msg.sender] = id; // E3
        _bindKey(id, consPubKey);
        _bindDuty(id, duty, msg.sender);
        activationQueue.push(id);
        emit Registered(id, msg.sender, consPubKey, e + 1);
    }

    /// Operator replaces the duty address (lost or compromised node key). The old address stays
    /// attributable to this id for heights before the change (double-attest evidence).
    function setDuty(address duty, bytes calldata dutyPop) external {
        uint64 id = _idOf(msg.sender);
        Validator storage v = validators[id];
        if (v.status == Status.Withdrawn || v.tombstoned) revert ErrNotValidator();
        _checkDutyPoP(duty, dutyPop);
        dutyRetiredAt[v.duty] = uint64(block.number);
        _bindDuty(id, duty, msg.sender);
    }

    /// FINALITY, on each accepted attestation: an attesting Active, unseated validator is online,
    /// so it enters the draw list one epoch ahead (spec: ready list locked before the seed exists).
    function markReady(uint64 id) external onlyFrom(Sys.FINALITY) {
        Validator storage v = validators[id];
        uint32 e = _epoch();
        if (lastAttestEpoch[id] != e) lastAttestEpoch[id] = e; // every attester, seated or not
        uint32 drawEpoch = e + 1;
        if (v.status != Status.Active || v.seated || v.readyEpoch == drawEpoch) return;
        v.readyEpoch = drawEpoch;
        readyList[drawEpoch].push(id);
        emit Ready(id, drawEpoch);
    }

    function requestExit() external {
        uint64 id = _idOf(msg.sender);
        Validator storage v = validators[id];
        Status s = v.status;
        if (s != Status.Pending && s != Status.Active && s != Status.Jailed) revert ErrCannotExit();
        if (s == Status.Active) activeCount -= 1;
        v.status = Status.Exiting;
        exitQueue.push(id);
        emit ExitRequested(id, _epoch());
    }

    function withdraw() external nonReentrant {
        uint64 id = _idOf(msg.sender);
        Validator storage v = validators[id];
        if (v.status != Status.Unbonding) revert ErrNotUnbonding(); // C1
        if (block.number < v.unbondEndHeight) revert ErrStillUnbonding(); // C2
        uint256 amt = v.bond;
        v.bond = 0; // E1 before transfer
        v.status = Status.Withdrawn;
        _send(msg.sender, amt);
        emit Withdrawn(id, amt);
    }

    function rotateKey(bytes32 newKey, bytes calldata pop) external {
        uint64 id = _idOf(msg.sender);
        Validator storage v = validators[id];
        if (v.status != Status.Pending && v.status != Status.Active) revert ErrCannotRotate(); // C1
        if (v.seated) revert ErrSeated(); // C2
        uint32 e = _epoch();
        if (v.rotationEpochPlus1 != 0 && e + 1 < v.rotationEpochPlus1 + Sys.KEY_ROTATION_COOLDOWN) {
            revert ErrCooldown(); // C3
        }
        if (newKey == bytes32(0)) revert ErrBadKey(); // C4
        if (keyOwner[newKey] != 0) revert ErrKeyUsed();
        _checkPoP(newKey, "ROTATE", pop); // C5
        v.consPubKey = newKey; // E1: old key stays mapped, so evidence on it still slashes
        _bindKey(id, newKey);
        v.rotationEpochPlus1 = e + 1; // E2
        emit KeyRotated(id, newKey);
    }

    /// Operator unjail; pays the top-up when the jail came with a slash.
    function unjail() external payable {
        _unjail(_idOf(msg.sender), msg.value);
    }

    /// Duty unjail (zero-fee duty tx): only after a slash-free jail, i.e. the bond is still full.
    /// The node sending it proves it is back online.
    function unjailByDuty() external {
        uint64 id = idOfDuty(msg.sender);
        if (id == 0) revert ErrNotValidator();
        _unjail(id, 0);
    }

    function _unjail(uint64 id, uint256 topUp) internal {
        Validator storage v = validators[id];
        if (v.status != Status.Jailed) revert ErrNotJailed(); // C1
        if (_epoch() < v.jailedUntilEpoch) revert ErrStillJailed(); // C2
        if (uint256(v.bond) + topUp != Sys.BOND) revert ErrWrongTopUp(); // C3
        v.bond = uint96(Sys.BOND);
        v.status = Status.Active;
        v.activeSince = uint64(block.number);
        activeCount += 1;
        emit Unjailed(id);
    }

    /// Anyone may jail an Active validator that attested no checkpoint during the last
    /// INACTIVITY_EPOCHS completed epochs (Q18). Same rule as the epoch-end sweep; no slash.
    function reportInactive(uint64 id) external {
        uint32 e = _epoch();
        if (e == 0 || !_inactive(id, e - 1)) revert ErrNotInactive();
        _toReserve(_slash(id, 0, SlashKind.Inactivity, false));
    }

    // ------------------------------------------------------------------ system hooks (BRIDGE)

    /// Called every block with the consensus addresses that signed the previous block.
    /// BRIDGE, every block: signers and absentees of the last commit. Returns the seated absentees
    /// that have not signed for EVICT_AFTER blocks; the bridge asks COMMITTEE to replace them.
    /// Absentees cost nothing while everyone signs; lastSigned shares the signCount slot.
    function recordSigners(uint64, address[] calldata signers, address[] calldata absent)
        external
        onlySystem
        returns (uint64[] memory due)
    {
        uint32 e = _epoch();
        epochBlocks[e] += 1;
        for (uint256 i; i < signers.length; ++i) {
            uint64 id = idOfConsAddr[signers[i]];
            if (id == 0) continue;
            Validator storage v = validators[id];
            if (v.signEpoch != e) {
                v.signEpoch = e;
                v.signCount = 1;
            } else {
                v.signCount += 1;
            }
            v.lastSigned = uint64(block.number);
        }
        due = new uint64[](absent.length);
        uint256 n;
        for (uint256 i; i < absent.length; ++i) {
            uint64 id = idOfConsAddr[absent[i]];
            if (id == 0) continue;
            Validator storage v = validators[id];
            if (v.seated && block.number >= v.lastSigned + Sys.EVICT_AFTER) due[n++] = id;
        }
        assembly ("memory-safe") {
            mstore(due, n)
        }
    }

    /// Double-sign evidence, already verified by the consensus engine.
    function applyEvidence(address[] calldata offenders) external onlySystem {
        uint256 n = offenders.length < Sys.MAX_EVIDENCE_PER_BLOCK ? offenders.length : Sys.MAX_EVIDENCE_PER_BLOCK;
        uint256 toReserve;
        for (uint256 i; i < n; ++i) {
            uint64 id = idOfConsAddr[offenders[i]];
            if (id != 0) toReserve += _slash(id, Sys.SLASH_DOUBLE_SIGN_PPM, SlashKind.DoubleSign, true);
        }
        _toReserve(toReserve);
    }

    // ------------------------------------------------------------------ COMMITTEE hooks

    function genesisRegister(address[] calldata ops, bytes32[] calldata keys, address[] calldata duties)
        external
        onlyFrom(Sys.COMMITTEE)
        returns (uint64[] memory ids)
    {
        if (
            lastId != 0 || ops.length != keys.length || ops.length != duties.length
                || address(this).balance != ops.length * Sys.BOND
        ) {
            revert ErrGenesis();
        }
        ids = new uint64[](ops.length);
        for (uint256 i; i < ops.length; ++i) {
            if (ops[i] == address(0) || idOfOperator[ops[i]] != 0) revert ErrOperatorExists();
            if (keys[i] == bytes32(0) || keyOwner[keys[i]] != 0) revert ErrKeyUsed();
            uint64 id = ++lastId;
            Validator storage v = validators[id];
            v.operator = ops[i];
            v.consPubKey = keys[i];
            v.bond = uint96(Sys.BOND);
            v.status = Status.Active;
            v.seated = true;
            idOfOperator[ops[i]] = id;
            _bindKey(id, keys[i]);
            _bindDuty(id, duties[i], ops[i]);
            ids[i] = id;
            emit Registered(id, ops[i], keys[i], 0);
        }
        activeCount = uint32(ops.length);
    }

    /// Epoch-end staking work (spec §5 OnEpochEnd_Stake). Bounded: |members| + 100 + 100.
    function onEpochEndStake(uint32 e, uint64[] calldata fullEpochMembers) external onlyFrom(Sys.COMMITTEE) {
        // S1 downtime: members seated for the whole epoch must sign >= MIN_SIGNED_PCT of recorded blocks
        uint256 threshold = uint256(epochBlocks[e]) * Sys.MIN_SIGNED_PCT / 100; // round down
        uint256 toReserve;
        for (uint256 i; i < fullEpochMembers.length; ++i) {
            uint64 id = fullEpochMembers[i];
            if (_signedIn(id, e) < threshold) {
                toReserve += _slash(id, Sys.SLASH_DOWNTIME_PPM, SlashKind.Downtime, false);
            }
        }
        // S1b inactivity sweep (Q18): INACTIVITY_SCAN ids per epoch, wrapping over 1..lastId
        toReserve += _sweepInactive(e);
        // S2 activations (FIFO, bounded per epoch)
        uint256 h = activationHead;
        uint256 end = h + Sys.MAX_ACTIVATIONS_PER_EPOCH;
        if (end > activationQueue.length) end = activationQueue.length;
        for (; h < end; ++h) {
            uint64 id = activationQueue[h];
            Validator storage v = validators[id];
            if (v.status != Status.Pending) continue; // exited or slashed while pending
            v.status = Status.Active;
            v.activeSince = uint64(block.number);
            activeCount += 1;
            emit Activated(id);
        }
        activationHead = h;
        // S3 exits (FIFO, bounded); seated members go to the back until COMMITTEE unseats them
        h = exitHead;
        end = h + Sys.MAX_EXITS_PER_EPOCH;
        if (end > exitQueue.length) end = exitQueue.length;
        for (; h < end; ++h) {
            uint64 id = exitQueue[h];
            Validator storage v = validators[id];
            if (v.status != Status.Exiting && v.status != Status.Tombstoned) continue; // stale entry
            if (v.seated) {
                exitQueue.push(id);
                continue;
            }
            if (v.bond == 0) continue; // fully slashed tombstone: nothing to unbond
            v.status = Status.Unbonding;
            v.unbondEndHeight = uint64(block.number) + Sys.UNBONDING_BLOCKS;
            emit Unbonding(id, v.unbondEndHeight);
        }
        exitHead = h;
        _toReserve(toReserve); // single transfer after all effects
    }

    function setSeated(uint64[] calldata ids, bool seated) external onlyFrom(Sys.COMMITTEE) {
        for (uint256 i; i < ids.length; ++i) {
            Validator storage v = validators[ids[i]];
            v.seated = seated;
            if (seated) v.lastSigned = uint64(block.number); // the missed-block streak starts at seating
        }
    }

    // ------------------------------------------------------------------ slashing

    function slash(uint64 id, uint32 ppm, SlashKind kind, bool tombstone) external {
        if (msg.sender != Sys.RANDOM && msg.sender != Sys.FINALITY) revert ErrNotAuthorized();
        _toReserve(_slash(id, ppm, kind, tombstone));
    }

    /// Effects only; returns the slashed amount, which the caller sends to RESERVE once, last.
    function _slash(uint64 id, uint32 ppm, SlashKind kind, bool tombstone) internal returns (uint256 amt) {
        Validator storage v = validators[id];
        if (v.status == Status.None || v.status == Status.Withdrawn || v.tombstoned) return 0; // C1 idempotent
        amt = _ppmCeil(v.bond, ppm); // E1 round up, capped
        // forge-lint: disable-next-line(unsafe-typecast)
        v.bond -= uint96(amt); // amt <= bond
        Status s = v.status;
        if (tombstone) {
            // E3
            if (s == Status.Active) activeCount -= 1;
            v.tombstoned = true;
            if (s != Status.Unbonding) {
                v.status = Status.Tombstoned;
                if (v.bond != 0 && s != Status.Exiting) exitQueue.push(id);
            }
        } else if (s == Status.Active || s == Status.Pending) {
            if (s == Status.Active) activeCount -= 1;
            v.status = Status.Jailed;
            v.jailedUntilEpoch = _epoch() + Sys.JAIL_EPOCHS;
            emit Jailed(id, v.jailedUntilEpoch);
        }
        emit Slashed(id, kind, amt, tombstone);
    }

    /// E2: slashed funds go to RESERVE, never burned (INV-TOKEN-1). RESERVE.receive() is empty.
    function _toReserve(uint256 amt) internal {
        if (amt != 0) _send(Sys.RESERVE, amt);
    }

    /// Active since before epoch e+1-INACTIVITY_EPOCHS began, and no attestation in epochs
    /// e+1-INACTIVITY_EPOCHS .. e (e = last completed epoch). Pending/jailed/exiting: never.
    /// Guard: the rule applies only if a checkpoint inside the window was finalized, i.e. more than
    /// 2/3 of the pool could attest. A systemic failure (no checkpoints, a FINALITY bug) jails no one.
    function _inactive(uint64 id, uint32 e) internal view returns (bool) {
        if (e + 1 < Sys.INACTIVITY_EPOCHS) return false;
        Validator storage v = validators[id];
        uint32 first = e + 1 - Sys.INACTIVITY_EPOCHS; // first epoch of the window
        return v.status == Status.Active && v.activeSince <= uint64(first) * Sys.EPOCH_LENGTH
            && lastAttestEpoch[id] < first && _finalizedSince(first);
    }

    function _finalizedSince(uint32 first) internal view returns (bool) {
        return IFinality(Sys.FINALITY).lastFinal() > uint64(first) * Sys.EPOCH_LENGTH;
    }

    function _sweepInactive(uint32 e) internal returns (uint256 toReserve) {
        uint64 last = lastId;
        if (last == 0 || e + 1 < Sys.INACTIVITY_EPOCHS || !_finalizedSince(e + 1 - Sys.INACTIVITY_EPOCHS)) return 0;
        uint64 id = inactivityCursor;
        uint256 n = Sys.INACTIVITY_SCAN < last ? Sys.INACTIVITY_SCAN : last;
        for (uint256 i; i < n; ++i) {
            id = id >= last ? 1 : id + 1;
            if (_inactive(id, e)) toReserve += _slash(id, 0, SlashKind.Inactivity, false);
        }
        inactivityCursor = id;
    }

    // ------------------------------------------------------------------ views

    function getValidator(uint64 id) external view returns (Validator memory) {
        return validators[id];
    }

    /// Current duty address -> id (0 if unknown or retired).
    function idOfDuty(address duty) public view returns (uint64 id) {
        id = dutyOwner[duty];
        if (id != 0 && validators[id].duty != duty) id = 0;
    }

    /// Id a duty signature at `height` is attributable to: the address was this id's duty then
    /// (bound at or before `height`, not yet retired).
    function dutyOf(address signer, uint64 height) external view returns (uint64 id) {
        id = dutyOwner[signer];
        uint64 retired = dutyRetiredAt[signer];
        if (id != 0 && (height < dutyBoundAt[signer] || (retired != 0 && height >= retired))) id = 0;
    }

    /// What a duty key signs (raw ECDSA, no prefix) to be bound to `operator`'s validator.
    function dutyDigest(address operator) public view returns (bytes32) {
        return keccak256(abi.encodePacked("nira-duty-key-v1", block.chainid, operator));
    }

    /// Explorer page: validators fromId .. fromId+count-1 (capped at lastId), with blocks signed
    /// in the current epoch. count is capped at 200 to bound eth_call work.
    function getValidators(uint64 fromId, uint64 count)
        external
        view
        returns (uint64[] memory ids, Validator[] memory vals, uint32[] memory signedNow)
    {
        if (fromId == 0) fromId = 1;
        uint64 end = fromId > lastId ? fromId : uint64(_min(uint256(fromId) + _min(count, 200), uint256(lastId) + 1));
        uint256 n = end - fromId;
        ids = new uint64[](n);
        vals = new Validator[](n);
        signedNow = new uint32[](n);
        uint32 e = _epoch();
        for (uint256 i; i < n; ++i) {
            uint64 id = fromId + uint64(i);
            (ids[i], vals[i], signedNow[i]) = (id, validators[id], _signedIn(id, e));
        }
    }

    function signedIn(uint64 id, uint32 e) external view returns (uint32) {
        return _signedIn(id, e);
    }

    function readyLength(uint32 e) external view returns (uint256) {
        return readyList[e].length;
    }

    function readyAt(uint32 e, uint256 i) external view returns (uint64) {
        return readyList[e][i];
    }

    /// For the committee draw: may this validator be seated now (Active and unseated)?
    function drawable(uint64 id) external view returns (bool) {
        Validator storage v = validators[id];
        return v.status == Status.Active && !v.seated;
    }

    function statusOf(uint64[] calldata ids) external view returns (Status[] memory s) {
        s = new Status[](ids.length);
        for (uint256 i; i < ids.length; ++i) {
            s[i] = validators[ids[i]].status;
        }
    }

    function keysOf(uint64[] calldata ids) external view returns (bytes32[] memory keys, address[] memory ops) {
        keys = new bytes32[](ids.length);
        ops = new address[](ids.length);
        for (uint256 i; i < ids.length; ++i) {
            Validator storage v = validators[ids[i]];
            keys[i] = v.consPubKey;
            ops[i] = v.operator;
        }
    }

    function queueLengths() external view returns (uint256 activations, uint256 exits) {
        return (activationQueue.length - activationHead, exitQueue.length - exitHead);
    }

    // ------------------------------------------------------------------ internal

    /// Duty address: nonzero, never used before as a duty or operator, never the operator itself
    /// (keeps the funded operator key off the node).
    function _bindDuty(uint64 id, address duty, address operator) internal {
        if (duty == address(0) || duty == operator || dutyOwner[duty] != 0 || idOfOperator[duty] != 0) {
            revert ErrBadDuty();
        }
        dutyOwner[duty] = id;
        dutyBoundAt[duty] = uint64(block.number);
        validators[id].duty = duty;
        emit DutyChanged(id, duty);
    }

    /// The duty key signed dutyDigest(msg.sender): the key holder agreed to serve this operator.
    function _checkDutyPoP(address duty, bytes calldata sig) internal view {
        (address a, ECDSA.RecoverError err,) = ECDSA.tryRecoverCalldata(dutyDigest(msg.sender), sig);
        if (err != ECDSA.RecoverError.NoError || a != duty) revert ErrBadDuty();
    }

    function _min(uint256 a, uint256 b) internal pure returns (uint256) {
        return a < b ? a : b;
    }

    function _idOf(address op) internal view returns (uint64 id) {
        id = idOfOperator[op];
        if (id == 0) revert ErrNotValidator();
    }

    function _signedIn(uint64 id, uint32 e) internal view returns (uint32) {
        Validator storage v = validators[id];
        return v.signEpoch == e ? v.signCount : 0;
    }

    function _bindKey(uint64 id, bytes32 key) internal {
        keyOwner[key] = id;
        idOfConsAddr[consAddr(key)] = id;
    }

    /// CometBFT ed25519 address: first 20 bytes of sha256(pubkey).
    function consAddr(bytes32 key) public pure returns (address) {
        return address(bytes20(sha256(abi.encodePacked(key))));
    }

    function _checkPoP(bytes32 key, bytes memory tag, bytes calldata pop) internal view {
        bytes memory message = abi.encodePacked(tag, block.chainid, msg.sender);
        (bool ok, bytes memory ret) =
            Sys.ED25519.staticcall(abi.encodeCall(IEd25519.verify, (key, pop, message)));
        if (!ok || ret.length != 32 || abi.decode(ret, (uint256)) != 1) revert ErrBadPoP();
    }

    function _send(address to, uint256 amt) internal {
        (bool ok,) = to.call{value: amt}("");
        if (!ok) revert ErrTransfer();
    }
}
