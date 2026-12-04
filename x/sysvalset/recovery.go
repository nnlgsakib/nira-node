package sysvalset

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math/big"
	"sort"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/crypto"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/cosmos/evm/x/vm/statedb"

	"nira/sysabi"
)

// RecoveryStateHash is sha256 of the genesis app_state with sysvalset.recovery.signatures
// removed: what validators sign, so a signature covers the exact state they restart from.
func RecoveryStateHash(appState []byte) ([32]byte, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(appState, &m); err != nil {
		return [32]byte{}, err
	}
	var gs GenesisState
	if err := json.Unmarshal(m[ModuleName], &gs); err != nil {
		return [32]byte{}, err
	}
	if gs.Recovery == nil {
		return [32]byte{}, fmt.Errorf("no %s.recovery in app_state", ModuleName)
	}
	gs.Recovery.Signatures = nil
	m[ModuleName] = mustJSON(gs)
	bz, err := json.Marshal(m) // sorted top-level keys, compacted values: whitespace-insensitive
	if err != nil {
		return [32]byte{}, err
	}
	return sha256.Sum256(bz), nil
}

// RecoveryDigest = keccak256("nira-recovery-v1" ‖ chainId (32) ‖ haltHeight (8) ‖ stateHash).
func RecoveryDigest(chainID *big.Int, haltHeight int64, stateHash [32]byte) common.Hash {
	return crypto.Keccak256Hash([]byte("nira-recovery-v1"), common.LeftPadBytes(chainID.Bytes(), 32),
		binary.BigEndian.AppendUint64(nil, uint64(haltHeight)), stateHash[:])
}

// SetRecovery gives InitGenesis the values it cannot see itself (whole app_state, chain id).
func (k *Keeper) SetRecovery(stateHash [32]byte, chainID *big.Int) {
	k.recoveryHash, k.chainID = stateHash, chainID
}

func (k *Keeper) view(ctx sdk.Context, to common.Address, method string, args ...any) ([]any, error) {
	a := sysabi.ByAddress[to].ABI
	data, err := a.Pack(method, args...)
	if err != nil {
		return nil, err
	}
	cctx, _ := ctx.CacheContext()
	res, err := k.evm.CallEVMWithData(cctx, statedb.New(cctx, k.evm, statedb.NewEmptyTxConfig()), sysabi.SystemCaller, &to, data, false, false, big.NewInt(10_000_000))
	if err != nil {
		return nil, err
	}
	if res.Failed() {
		return nil, fmt.Errorf("%s: %s", method, res.VmError)
	}
	return a.Unpack(method, res.Ret)
}

// contractsInitialized: the EVM state already holds registered validators (restart from export).
func (k *Keeper) contractsInitialized(ctx sdk.Context) (bool, error) {
	out, err := k.view(ctx, sysabi.Staking, "lastId")
	if err != nil {
		return false, err
	}
	return out[0].(uint64) > 0, nil
}

// Recover verifies the recovery signatures (> 2/3 of the Active pool, distinct validators,
// current duty keys) and lets COMMITTEE.recover draw the new committee from the signers.
func (k *Keeper) Recover(ctx sdk.Context, p Params, r Recovery) ([]Member, error) {
	if k.chainID == nil {
		return nil, fmt.Errorf("recovery: state hash not set")
	}
	digest := RecoveryDigest(k.chainID, r.HaltHeight, k.recoveryHash)
	seen := map[uint64]bool{}
	var ids []uint64
	for i, s := range r.Signatures {
		sig, err := hexutil.Decode(s)
		if err != nil || len(sig) != 65 {
			return nil, fmt.Errorf("recovery: signature %d malformed", i)
		}
		if sig[64] >= 27 {
			sig[64] -= 27
		}
		pub, err := crypto.SigToPub(digest.Bytes(), sig)
		if err != nil {
			return nil, fmt.Errorf("recovery: signature %d: %w", i, err)
		}
		out, err := k.view(ctx, sysabi.Staking, "idOfDuty", crypto.PubkeyToAddress(*pub))
		if err != nil {
			return nil, err
		}
		id := out[0].(uint64)
		if id == 0 || seen[id] {
			continue // not a current duty key, or a duplicate: ignored, not counted
		}
		if out, err = k.view(ctx, sysabi.Staking, "getValidator", id); err != nil {
			return nil, err
		}
		var v sysabi.Validator
		abi.ConvertType(out[0], &v)
		if sysabi.StatusName(v.Status) != "active" {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	out, err := k.view(ctx, sysabi.Staking, "activeCount")
	if err != nil {
		return nil, err
	}
	active := int(out[0].(uint32))
	if len(ids)*3 <= active*2 {
		return nil, fmt.Errorf("recovery: %d valid signatures, need more than 2/3 of %d active validators", len(ids), active)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	var set []Member
	check := func(ret []byte) (err error) {
		if set, err = decodeCommittee(ret); err != nil {
			return err
		}
		return ValidateSet(pubKeys(set), nil, p.MaxSize, p.MaxSize)
	}
	if _, err := k.systemCall(ctx, p, p.CommitteeContract, recoveryGas, check, "recover", uint64(r.HaltHeight), ids); err != nil {
		return nil, err
	}
	return set, nil
}

// recoveryGas: one-off genesis-time call (pool-sized calldata), not a block call.
const recoveryGas = 200_000_000
