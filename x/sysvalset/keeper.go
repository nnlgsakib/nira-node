package sysvalset

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"sort"
	"strings"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	cmtcrypto "github.com/cometbft/cometbft/proto/tendermint/crypto"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/tracing"

	"cosmossdk.io/core/store"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"

	"github.com/cosmos/evm/x/vm/statedb"
	evmtypes "github.com/cosmos/evm/x/vm/types"

	"nira/duty"
	"nira/sysabi"
)

// EVMKeeper is the subset of x/vm the bridge needs.
type EVMKeeper interface {
	statedb.Keeper
	CallEVMWithData(ctx sdk.Context, stateDB *statedb.StateDB, from common.Address, contract *common.Address, data []byte, commit bool, callFromPrecompile bool, gasCap *big.Int) (*evmtypes.MsgEthereumTxResponse, error)
	ApplyMessage(ctx sdk.Context, stateDB *statedb.StateDB, msg core.Message, tracingHooks *tracing.Hooks, commit, callFromPrecompile, internal bool) (*evmtypes.MsgEthereumTxResponse, error)
}

type AccountKeeper interface {
	GetAccount(ctx context.Context, addr sdk.AccAddress) sdk.AccountI
	NewAccountWithAddress(ctx context.Context, addr sdk.AccAddress) sdk.AccountI
	SetAccount(ctx context.Context, acc sdk.AccountI)
}

type BankKeeper interface {
	GetAllBalances(ctx context.Context, addr sdk.AccAddress) sdk.Coins
	SendCoinsFromModuleToAccount(ctx context.Context, senderModule string, recipientAddr sdk.AccAddress, amt sdk.Coins) error
}

var (
	keyParams    = []byte{0x01}
	keySet       = []byte{0x02} // current consensus set, []Member sorted by pubkey
	keyStats     = []byte{0x03} // observability counters
	keyRecovered = []byte{0x05} // Recovered: the last halt recovery's link for JSON-RPC
)

// Stats are observability only (BRIDGE §3); they never influence consensus decisions.
type Stats struct {
	FailedEpochTransitions uint32 `json:"failed_epoch_transitions"`
	FailedBlockCalls       uint32 `json:"failed_block_calls"`
	LastError              string `json:"last_error"`
	LastErrorHeight        int64  `json:"last_error_height"`
}

// Bridge ABI. Signatures are the system entry points of STAKING / COMMITTEE (docs/spec).
const bridgeABIJSON = `[
 {"type":"function","name":"recordSigners","stateMutability":"nonpayable","inputs":[{"name":"height","type":"uint64"},{"name":"signers","type":"address[]"},{"name":"absent","type":"address[]"}],"outputs":[{"name":"due","type":"uint64[]"}]},
 {"type":"function","name":"evict","stateMutability":"nonpayable","inputs":[{"name":"ids","type":"uint64[]"}],"outputs":[{"name":"keys","type":"bytes32[]"},{"name":"operators","type":"address[]"}]},
 {"type":"function","name":"onEpochEnd","stateMutability":"nonpayable","inputs":[{"name":"epoch","type":"uint64"}],"outputs":[{"name":"keys","type":"bytes32[]"},{"name":"operators","type":"address[]"}]},
 {"type":"function","name":"initGenesis","stateMutability":"nonpayable","inputs":[{"name":"operators","type":"address[]"},{"name":"keys","type":"bytes32[]"},{"name":"duties","type":"address[]"}],"outputs":[{"name":"keys","type":"bytes32[]"},{"name":"operators","type":"address[]"}]},
 {"type":"function","name":"recover","stateMutability":"nonpayable","inputs":[{"name":"haltHeight","type":"uint64"}],"outputs":[{"name":"keys","type":"bytes32[]"},{"name":"operators","type":"address[]"}]},
 {"type":"function","name":"applyEvidence","stateMutability":"nonpayable","inputs":[{"name":"offenders","type":"address[]"}],"outputs":[]},
 {"type":"function","name":"openCheckpoint","stateMutability":"nonpayable","inputs":[{"name":"height","type":"uint64"}],"outputs":[]}
]`

var bridgeABI = func() abi.ABI {
	a, err := abi.JSON(strings.NewReader(bridgeABIJSON))
	if err != nil {
		panic(err)
	}
	return a
}()

type Keeper struct {
	storeService store.KVStoreService
	evm          EVMKeeper
	accounts     AccountKeeper
	bank         BankKeeper
	duties       []*duty.Duty // this block's duty txs, set by the app's PreBlocker
	due          []uint64     // this block's seated members due for eviction (BeginBlock → EndBlock)
	recoveryHash [32]byte     // InitChain only: RecoveryStateHash of the genesis app_state
	chainID      *big.Int     // InitChain only: EVM chain id (recovery digest)
}

func NewKeeper(ss store.KVStoreService, ak AccountKeeper, bk BankKeeper) *Keeper {
	return &Keeper{storeService: ss, accounts: ak, bank: bk}
}

// SetEVMKeeper breaks the construction cycle: x/vm needs this keeper as its StakingKeeper.
func (k *Keeper) SetEVMKeeper(ek EVMKeeper) { k.evm = ek }

func (k *Keeper) get(ctx context.Context, key []byte, v any) bool {
	bz, err := k.storeService.OpenKVStore(ctx).Get(key)
	if err != nil {
		panic(err)
	}
	if bz == nil {
		return false
	}
	if err := json.Unmarshal(bz, v); err != nil {
		panic(err)
	}
	return true
}

func (k *Keeper) set(ctx context.Context, key []byte, v any) {
	if err := k.storeService.OpenKVStore(ctx).Set(key, mustJSON(v)); err != nil {
		panic(err)
	}
}

func (k *Keeper) GetParams(ctx context.Context) Params {
	var p Params
	if !k.get(ctx, keyParams, &p) {
		return DefaultParams()
	}
	return p
}

// Recovered links the first block of a recovered chain to the halt block: CometBFT starts it with
// an empty parent, JSON-RPC reports Parent instead (explorers need an unbroken hash chain).
type Recovered struct {
	FirstHeight int64         `json:"first_height"`
	Parent      hexutil.Bytes `json:"parent"`
}

func (k *Keeper) GetRecovered(ctx context.Context) (r Recovered, ok bool) {
	ok = k.get(ctx, keyRecovered, &r)
	return r, ok
}

func (k *Keeper) GetSet(ctx context.Context) []Member {
	var s []Member
	k.get(ctx, keySet, &s)
	return s
}

func (k *Keeper) GetStats(ctx context.Context) Stats {
	var s Stats
	k.get(ctx, keyStats, &s)
	return s
}

func (k *Keeper) recordError(ctx sdk.Context, call string, epoch bool, err error) {
	observeFailure(call)
	s := k.GetStats(ctx)
	if epoch {
		s.FailedEpochTransitions++
	} else {
		s.FailedBlockCalls++
	}
	msg := err.Error()
	if len(msg) > 256 {
		msg = msg[:256]
	}
	s.LastError, s.LastErrorHeight = msg, ctx.BlockHeight()
	k.set(ctx, keyStats, s)
	logger(ctx).Error("system call failed", "call", call, "height", ctx.BlockHeight(), "epoch_transition", epoch, "err", msg)
}

// systemCall runs one gas-capped EVM call as SYSTEM_CALLER in a cached context.
// State is written only if the call succeeds and check (if any) accepts the return data,
// so a rejected committee also rolls back the contract's epoch transition (INV-BRIDGE-2).
// System gas is metered on its own meter and never charged to anyone (INV-BRIDGE-5).
func (k *Keeper) systemCall(ctx sdk.Context, p Params, to string, gas uint64, check func([]byte) error, method string, args ...any) (res *evmtypes.MsgEthereumTxResponse, err error) {
	if to == "" {
		return nil, fmt.Errorf("%s: contract not configured", method)
	}
	data, err := bridgeABI.Pack(method, args...)
	if err != nil {
		return nil, err
	}
	cctx, write := ctx.CacheContext()
	cctx = cctx.WithGasMeter(storetypes.NewGasMeter(gas))
	defer func() { // out-of-gas panics must never escape into block production
		if r := recover(); r != nil {
			res, err = nil, fmt.Errorf("%s: panic: %v", method, r)
		}
	}()
	contract := common.HexToAddress(to)
	res, calls, err := k.callEVM(cctx, common.HexToAddress(p.SystemCaller), &contract, data, gas)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	if res.Failed() {
		return nil, fmt.Errorf("%s: vm error: %s", method, res.VmError)
	}
	if check != nil {
		if err := check(res.Ret); err != nil {
			return nil, fmt.Errorf("%s: rejected: %w", method, err)
		}
	}
	write()
	logs := evmtypes.LogsToEthereum(res.Logs)
	observeLogs(ctx, "system:"+method, logs)
	if len(logs) > 0 { // calls without events (recordSigners every block) are not shown
		emitSystemTx(ctx, common.HexToAddress(p.SystemCaller), contract, data, res.GasUsed, logs, calls)
	}
	return res, nil
}

// maxEvidencePerCall matches the contract's MAX_EVIDENCE_PER_BLOCK; larger batches are chunked.
const maxEvidencePerCall = 16

// BeginBlock (BRIDGE S1–S3): last-commit signers, double-sign evidence, checkpoint opening.
// Each call is gas-capped and isolated: a failure is recorded and the block continues.
func (k *Keeper) BeginBlock(ctx context.Context) error {
	sctx := sdk.UnwrapSDKContext(ctx)
	p := k.GetParams(sctx)
	if p.SignersContract == "" || sctx.BlockHeight() <= 1 {
		return nil
	}
	defer k.runDuties(sctx, p) // deferred: runs after evidence and checkpoint (LIFO)
	defer k.evidenceAndCheckpoint(sctx, p)
	k.due = nil
	votes := sctx.CometInfo().GetLastCommit().Votes()
	signers := make([]common.Address, 0, votes.Len())
	var absent []common.Address // no vote at all (flag 1); a nil vote (3) still proves the node is up
	for i := 0; i < votes.Len(); i++ {
		v := votes.Get(i)
		switch v.GetBlockIDFlag() {
		case 2: // BlockIDFlagCommit
			signers = append(signers, common.BytesToAddress(v.Validator().Address()))
		case 1: // BlockIDFlagAbsent
			absent = append(absent, common.BytesToAddress(v.Validator().Address()))
		}
	}
	mSigners.Set(float64(len(signers)))
	beginSummary(len(signers), votes.Len())
	if len(signers) < votes.Len() && final(sctx) {
		logger(sctx).Debug("missed signatures", "height", sctx.BlockHeight()-1, "signed", len(signers), "validators", votes.Len())
	}
	if absent == nil {
		absent = []common.Address{}
	}
	if res, err := k.systemCall(sctx, p, p.SignersContract, p.BlockGas, nil, "recordSigners", uint64(sctx.BlockHeight()-1), signers, absent); err != nil {
		k.recordError(sctx, "recordSigners", false, err)
	} else {
		mBlockGas.Set(float64(res.GasUsed))
		if out, err := bridgeABI.Unpack("recordSigners", res.Ret); err == nil {
			k.due, _ = out[0].([]uint64)
		}
	}
	return nil
}

func (k *Keeper) evidenceAndCheckpoint(sctx sdk.Context, p Params) {
	ev := sctx.CometInfo().GetEvidence()
	var offenders []common.Address
	for i := 0; i < ev.Len(); i++ {
		offenders = append(offenders, common.BytesToAddress(ev.Get(i).Validator().Address()))
	}
	if len(offenders) > 0 && final(sctx) {
		logger(sctx).Warn("double-sign evidence", "height", sctx.BlockHeight(), "offenders", len(offenders))
	}
	for len(offenders) > 0 { // S2, chunked so no verified evidence is dropped
		n := min(len(offenders), maxEvidencePerCall)
		if _, err := k.systemCall(sctx, p, p.SignersContract, p.BlockGas, nil, "applyEvidence", offenders[:n]); err != nil {
			k.recordError(sctx, "applyEvidence", false, err)
		}
		offenders = offenders[n:]
	}
	if cp := sctx.BlockHeight() - 1; p.FinalityContract != "" && cp > 0 && cp%p.FinInterval == 0 { // S3
		if _, err := k.systemCall(sctx, p, p.FinalityContract, p.BlockGas, nil, "openCheckpoint", uint64(cp)); err != nil {
			k.recordError(sctx, "openCheckpoint", false, err)
		}
	}
}

// SetBlockDuties hands BeginBlock the block's duty txs (from PreBlocker, already checked by
// duty.ForBlock: format, signature, liveness, count).
func (k *Keeper) SetBlockDuties(d []*duty.Duty) { k.duties = d }

func (k *Keeper) runDuties(ctx sdk.Context, p Params) {
	for _, d := range k.duties {
		err := k.RunDuty(ctx, p, d, true)
		observeDuty(ctx, d, err)
	}
	k.duties = nil
}

// RunDuty executes one duty as an EVM call from the duty address: no fee, no nonce, gas capped
// at duty.Gas. The signer must be a validator's current duty address; contracts check the rest.
// commit=false is the mempool admission check (on a throwaway query context).
func (k *Keeper) RunDuty(ctx sdk.Context, p Params, d *duty.Duty, commit bool) (err error) {
	data, _ := sysabi.StakingABI.Pack("idOfDuty", d.Signer)
	staking := common.HexToAddress(p.SignersContract)
	cctx, write := ctx.CacheContext()
	cctx = cctx.WithGasMeter(storetypes.NewGasMeter(2 * duty.Gas))
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("duty panic: %v", r)
		}
	}()
	res, err := k.evm.CallEVMWithData(cctx, statedb.New(cctx, k.evm, statedb.NewEmptyTxConfig()), common.HexToAddress(p.SystemCaller), &staking, data, false, false, big.NewInt(100_000))
	if err != nil {
		return err
	}
	if new(big.Int).SetBytes(res.Ret).Sign() == 0 {
		return fmt.Errorf("duty: %s is not a validator duty address", d.Signer)
	}
	if acc := sdk.AccAddress(d.Signer.Bytes()); k.accounts.GetAccount(cctx, acc) == nil {
		k.accounts.SetAccount(cctx, k.accounts.NewAccountWithAddress(cctx, acc)) // x/vm reads its nonce
	}
	res, calls, err := k.callEVM(cctx, d.Signer, &d.To, d.Data, duty.Gas)
	if err != nil {
		return err
	}
	if commit {
		write()
		logs := evmtypes.LogsToEthereum(res.Logs)
		observeLogs(ctx, "duty:"+d.Signer.Hex(), logs)
		emitSystemTx(ctx, d.Signer, d.To, d.Data, res.GasUsed, logs, calls)
	}
	return nil
}

// InitChainSet registers the genesis validators in the contracts and returns the set they report.
// The contract is the single source of truth; a failure here must stop the chain from starting.
func (k *Keeper) InitChainSet(ctx sdk.Context, p Params, vals []Member) ([]Member, error) {
	ops := make([]common.Address, len(vals))
	keys := make([][32]byte, len(vals))
	duties := make([]common.Address, len(vals))
	for i, v := range vals {
		ops[i] = common.HexToAddress(v.Operator)
		duties[i] = common.HexToAddress(v.Duty)
		copy(keys[i][:], v.PubKey)
	}
	var set []Member
	check := func(ret []byte) (err error) {
		if set, err = decodeCommittee(ret); err != nil {
			return err
		}
		return ValidateSet(pubKeys(set), nil, p.MaxSize, p.MaxSize)
	}
	_, err := k.systemCall(ctx, p, p.CommitteeContract, p.EpochGas, check, "initGenesis", ops, keys, duties)
	return set, err
}

// EndBlock: sweep fees to RESERVE every block, and at an epoch boundary turn the
// contract's committee into validator updates (BRIDGE EndBlock S1–S5).
func (k *Keeper) EndBlock(ctx context.Context) ([]abci.ValidatorUpdate, error) {
	sctx := sdk.UnwrapSDKContext(ctx)
	k.sweepFees(sctx)

	p := k.GetParams(sctx)
	defer func() { logBlock(sctx, p, len(k.GetSet(sctx))) }()
	due := k.due
	k.due = nil
	if p.CommitteeContract == "" {
		return nil, nil
	}
	if sctx.BlockHeight()%p.EpochLength != 0 {
		return k.evict(sctx, p, due), nil
	}
	epoch := uint64(sctx.BlockHeight() / p.EpochLength)
	var next []Member
	check := func(ret []byte) (err error) {
		if next, err = decodeCommittee(ret); err != nil {
			return err
		}
		return ValidateSet(pubKeys(next), pubKeys(k.GetSet(sctx)), p.MaxSize, p.MaxChange)
	}
	start := time.Now()
	res, err := k.systemCall(sctx, p, p.CommitteeContract, p.EpochGas, check, "onEpochEnd", epoch)
	if err != nil {
		k.recordError(sctx, "onEpochEnd", true, err)
		return nil, nil // whole transition rolled back; previous committee stays
	}
	ups := k.applySet(sctx, next)
	added := 0
	for _, u := range ups {
		if u.Power > 0 {
			added++
		}
	}
	observeEpoch(sctx, epoch, res.GasUsed, time.Since(start), len(next), added, len(ups)-added)
	return ups, nil
}

// evict replaces seated members that stopped signing (COMMITTEE.evict), mid-epoch. Same
// validation as an epoch transition; on any error the committee is left unchanged.
func (k *Keeper) evict(sctx sdk.Context, p Params, due []uint64) []abci.ValidatorUpdate {
	if len(due) == 0 {
		return nil
	}
	var next []Member
	check := func(ret []byte) (err error) {
		if next, err = decodeCommittee(ret); err != nil {
			return err
		}
		return ValidateSet(pubKeys(next), pubKeys(k.GetSet(sctx)), p.MaxSize, p.MaxChange)
	}
	if _, err := k.systemCall(sctx, p, p.CommitteeContract, p.EpochGas, check, "evict", due); err != nil {
		k.recordError(sctx, "evict", false, err)
		return nil
	}
	ups := k.applySet(sctx, next)
	if len(ups) > 0 {
		mEvicted.Add(float64(len(ups) / 2))
		if final(sctx) {
			logger(sctx).Warn("committee members replaced after missing blocks", "height", sctx.BlockHeight(), "due", due, "updates", len(ups))
		}
	}
	return ups
}

func decodeCommittee(ret []byte) ([]Member, error) {
	out, err := bridgeABI.Unpack("onEpochEnd", ret)
	if err != nil {
		return nil, err
	}
	keys, ok1 := out[0].([][32]byte)
	ops, ok2 := out[1].([]common.Address)
	if !ok1 || !ok2 || len(keys) != len(ops) {
		return nil, fmt.Errorf("onEpochEnd: malformed return (%d keys, %d operators)", len(keys), len(ops))
	}
	ms := make([]Member, len(keys))
	for i := range keys {
		ms[i] = Member{PubKey: append([]byte(nil), keys[i][:]...), Operator: ops[i].Hex()}
	}
	return ms, nil
}

func pubKeys(ms []Member) [][]byte {
	out := make([][]byte, len(ms))
	for i, m := range ms {
		out[i] = m.PubKey
	}
	return out
}

// applySet stores the new set and returns removals (power 0) + additions (power 1), ordered by key bytes.
func (k *Keeper) applySet(ctx sdk.Context, next []Member) []abci.ValidatorUpdate {
	sort.Slice(next, func(i, j int) bool { return bytes.Compare(next[i].PubKey, next[j].PubKey) < 0 })
	prev := k.GetSet(ctx)
	in := func(set []Member, pk []byte) bool {
		i := sort.Search(len(set), func(i int) bool { return bytes.Compare(set[i].PubKey, pk) >= 0 })
		return i < len(set) && bytes.Equal(set[i].PubKey, pk)
	}
	var ups []abci.ValidatorUpdate
	for _, m := range prev {
		if !in(next, m.PubKey) {
			ups = append(ups, update(m.PubKey, 0))
		}
	}
	for _, m := range next {
		if !in(prev, m.PubKey) {
			ups = append(ups, update(m.PubKey, 1))
		}
	}
	sort.SliceStable(ups, func(i, j int) bool {
		return bytes.Compare(ups[i].PubKey.GetEd25519(), ups[j].PubKey.GetEd25519()) < 0
	})
	k.set(ctx, keySet, next)
	k.rememberOperators(ctx, next)
	return ups
}

func update(pk []byte, power int64) abci.ValidatorUpdate {
	return abci.ValidatorUpdate{PubKey: cmtcrypto.PublicKey{Sum: &cmtcrypto.PublicKey_Ed25519{Ed25519: pk}}, Power: power}
}

// sweepFees moves everything the fee collector holds to RESERVE: no burn (INV-EXEC-2, INV-TOKEN-5).
// Runs after x/bank's EndBlocker has credited the virtual fee account.
func (k *Keeper) sweepFees(ctx sdk.Context) {
	p := k.GetParams(ctx)
	if p.ReserveContract == "" {
		return
	}
	fees := k.bank.GetAllBalances(ctx, authtypes.NewModuleAddress(authtypes.FeeCollectorName))
	if fees.IsZero() {
		return
	}
	if err := k.bank.SendCoinsFromModuleToAccount(ctx, authtypes.FeeCollectorName, common.HexToAddress(p.ReserveContract).Bytes(), fees); err != nil {
		panic(fmt.Errorf("fee sweep: %w", err)) // conservation failure must halt, never silently burn
	}
}
