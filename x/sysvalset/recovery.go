package sysvalset

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math/big"
	"time"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/crypto"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/cosmos/evm/x/vm/statedb"

	"nira/duty"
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
	return duty.RecoveryDigest(chainID, haltHeight, stateHash)
}

// RecoveryQuorum is the rule InitChain applies to a recovery: the signers are more than 2/3 of
// the Active pool (who restarts the chain) and more than 1/3 of the committee at the halt. The
// second part makes the restart safe: a halted chain needs more than 2/3 of that committee to
// sign its next blocks, and signers lock their consensus key before they sign the recovery
// (automatic recovery) or stop their node (manual), so the halted chain can never continue
// unless validators sign both, which needs the BFT assumption to fail.
func RecoveryQuorum(signers map[uint64]bool, active int, committee []uint64) error {
	if len(signers)*3 <= active*2 {
		return fmt.Errorf("recovery: %d valid signatures, need more than 2/3 of %d active validators", len(signers), active)
	}
	n := 0
	for _, id := range committee {
		if signers[id] {
			n++
		}
	}
	if n*3 <= len(committee) {
		return fmt.Errorf("recovery: %d of %d committee members signed, need more than 1/3", n, len(committee))
	}
	return nil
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

// Recover verifies the recovery signatures (RecoveryQuorum: distinct Active validators by their
// current duty keys) and lets COMMITTEE.recover draw the new committee from the Active pool. The
// signatures authorize the restart but do not shape the new state: nodes that collected different
// valid signature sets start the same chain.
func (k *Keeper) Recover(ctx sdk.Context, p Params, r Recovery) ([]Member, error) {
	if k.chainID == nil {
		return nil, fmt.Errorf("recovery: state hash not set")
	}
	// genesis_time is outside the signed app_state; the signed halt time fixes it
	if !ctx.BlockTime().Equal(r.GenesisTime()) {
		return nil, fmt.Errorf("recovery: genesis_time %s, must be the halt block time + 1s (%s)",
			ctx.BlockTime().UTC().Format(time.RFC3339Nano), r.GenesisTime().Format(time.RFC3339Nano))
	}
	digest := RecoveryDigest(k.chainID, r.HaltHeight, k.recoveryHash)
	seen := map[uint64]bool{}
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
	}
	out, err := k.view(ctx, sysabi.Staking, "activeCount")
	if err != nil {
		return nil, err
	}
	active := int(out[0].(uint32))
	if out, err = k.view(ctx, sysabi.Committee, "getCommittee"); err != nil {
		return nil, err
	}
	if err := RecoveryQuorum(seen, active, out[0].([]uint64)); err != nil {
		return nil, err
	}
	var set []Member
	check := func(ret []byte) (err error) {
		if set, err = decodeCommittee(ret); err != nil {
			return err
		}
		return ValidateSet(pubKeys(set), nil, p.MaxSize, p.MaxSize)
	}
	if _, err := k.systemCall(ctx, p, p.CommitteeContract, recoveryGas, check, "recover", uint64(r.HaltHeight)); err != nil {
		return nil, err
	}
	k.set(ctx, keyRecovered, Recovered{FirstHeight: r.HaltHeight + 2, Parent: r.HaltBlockHash})
	return set, nil
}

// recoveryGas: one-off genesis-time call (pool-sized calldata), not a block call.
const recoveryGas = 200_000_000
