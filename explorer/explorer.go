// Package explorer serves Nira's native chain data — chain identity, consensus state, committee,
// validators, checkpoints, rewards and supply — read in-process from the system contracts at the
// latest committed height. Served as REST under /nira/v1 on the API server (:1317) and as the
// `nira_*` JSON-RPC namespace on the EVM JSON-RPC server (:8545).
//
// Read-only: every contract read is an eth_call-style call with commit=false on a query context.
// Results are cached per block height, so a burst of identical requests costs one evaluation.
package explorer

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/cosmos/evm/x/vm/statedb"

	"nira/config"
	"nira/sysabi"
	"nira/x/sysvalset"
)

type Bank interface {
	GetSupply(ctx context.Context, denom string) sdk.Coin
	GetBalance(ctx context.Context, addr sdk.AccAddress, denom string) sdk.Coin
}

type Service struct {
	QueryCtx   func(height int64, prove bool) (sdk.Context, error)
	LastHeight func() int64
	EVM        sysvalset.EVMKeeper
	Bank       Bank
	SV         *sysvalset.Keeper
	ChainID    string
	EVMChainID uint64

	mu      sync.Mutex
	cacheH  int64
	cache   map[string]any
	running map[string]*sync.WaitGroup
}

const (
	callGas      = 50_000_000 // per view call; views are bounded (getValidators caps at 200)
	maxCacheKeys = 2048       // per height
	MaxPage      = 200
)

var ErrNotFound = errors.New("not found")

// cached evaluates fn once per (height, key); concurrent callers for the same key wait for it.
func (s *Service) cached(key string, fn func(ctx sdk.Context, h int64) (any, error)) (any, error) {
	h := s.LastHeight()
	if h <= 0 {
		return nil, errors.New("no committed block yet")
	}
	s.mu.Lock()
	if s.cacheH != h {
		s.cacheH, s.cache, s.running = h, map[string]any{}, map[string]*sync.WaitGroup{}
	}
	if v, ok := s.cache[key]; ok {
		s.mu.Unlock()
		return v, nil
	}
	if wg, ok := s.running[key]; ok {
		s.mu.Unlock()
		wg.Wait()
		return s.cached(key, fn)
	}
	wg := &sync.WaitGroup{}
	wg.Add(1)
	s.running[key] = wg
	s.mu.Unlock()

	v, err := s.eval(h, fn)

	s.mu.Lock()
	if s.cacheH == h {
		delete(s.running, key)
		if err == nil && len(s.cache) < maxCacheKeys {
			s.cache[key] = v
		}
	}
	s.mu.Unlock()
	wg.Done()
	return v, err
}

func (s *Service) eval(h int64, fn func(sdk.Context, int64) (any, error)) (v any, err error) {
	defer func() {
		if r := recover(); r != nil {
			v, err = nil, fmt.Errorf("query panic: %v", r)
		}
	}()
	ctx, err := s.QueryCtx(h, false)
	if err != nil {
		return nil, err
	}
	return fn(ctx.WithGasMeter(storetypes.NewInfiniteGasMeter()), h)
}

// View runs a system-contract view on the latest committed state (uncached; duty runner).
func (s *Service) View(to common.Address, a abi.ABI, method string, args ...any) ([]any, error) {
	return s.ViewAt(0, to, a, method, args...)
}

// ViewAt runs a view at height h (0 = latest). An explicit height also works right after a
// restart, before the first new block, when the SDK refuses latest-height queries.
func (s *Service) ViewAt(h int64, to common.Address, a abi.ABI, method string, args ...any) ([]any, error) {
	v, err := s.eval(h, func(ctx sdk.Context, _ int64) (any, error) { return s.call(ctx, to, a, method, args...) })
	if err != nil {
		return nil, err
	}
	return v.([]any), nil
}

// call runs a view function of a system contract.
func (s *Service) call(ctx sdk.Context, to common.Address, a abi.ABI, method string, args ...any) ([]any, error) {
	data, err := a.Pack(method, args...)
	if err != nil {
		return nil, err
	}
	res, err := s.EVM.CallEVMWithData(ctx, statedb.New(ctx, s.EVM, statedb.NewEmptyTxConfig()), sysabi.SystemCaller, &to, data, false, false, big.NewInt(callGas)) // from: an account that always exists (views only, never committed)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	if res.Failed() {
		return nil, fmt.Errorf("%s: %s", method, res.VmError)
	}
	return a.Unpack(method, res.Ret)
}

// ------------------------------------------------------------------ response types

type Contracts struct {
	Staking   string `json:"staking"`
	Committee string `json:"committee"`
	Random    string `json:"random"`
	Finality  string `json:"finality"`
	Reserve   string `json:"reserve"`
	Ed25519   string `json:"ed25519_precompile"`
}

type ChainInfo struct {
	Name         string    `json:"name"`
	Network      string    `json:"network"`
	ChainID      string    `json:"chain_id"`
	EVMChainID   uint64    `json:"evm_chain_id"`
	Symbol       string    `json:"symbol"`
	Denom        string    `json:"denom"`
	Decimals     int       `json:"decimals"`
	Height       int64     `json:"height"`
	BlockTime    string    `json:"block_time"`
	EpochLength  int64     `json:"epoch_length"`
	FinInterval  int64     `json:"fin_interval"`
	CommitteeMax int       `json:"committee_max_size"`
	MaxChange    int       `json:"committee_max_change"`
	Bond         string    `json:"validator_bond"`
	Contracts    Contracts `json:"contracts"`
}

type Checkpoint struct {
	Height       uint64 `json:"height"`
	Hash         string `json:"hash"`
	Eligible     uint32 `json:"eligible"`
	Attestations uint32 `json:"attestations"`
	QuorumNeeded uint32 `json:"quorum_needed"`
	Final        bool   `json:"final"`
	Budget       string `json:"attester_budget"`
	WindowEnd    uint64 `json:"window_end_height"`
}

type Draw struct {
	Epoch uint32   `json:"epoch"`
	Seed  string   `json:"seed"`
	Added []uint64 `json:"added"`
}

type Consensus struct {
	Height                int64           `json:"height"`
	Epoch                 uint32          `json:"epoch"`
	EpochStartHeight      int64           `json:"epoch_start_height"`
	NextEpochHeight       int64           `json:"next_epoch_height"`
	BlocksRecordedInEpoch uint32          `json:"blocks_recorded_in_epoch"`
	CommitteeSize         int             `json:"committee_size"`
	CommitteeMaxSize      int             `json:"committee_max_size"`
	ActiveValidators      uint32          `json:"active_validators"`
	TotalRegistered       uint64          `json:"total_registered"`
	PendingActivations    uint64          `json:"pending_activations"`
	PendingExits          uint64          `json:"pending_exits"`
	ReadyForNextDraw      uint64          `json:"ready_for_next_draw"`
	LastDraw              Draw            `json:"last_draw"`
	Randomness            Randomness      `json:"randomness"`
	LastFinalizedHeight   uint64          `json:"last_finalized_height"`
	LastFinalizedHash     string          `json:"last_finalized_hash"`
	FinalityLagBlocks     int64           `json:"finality_lag_blocks"`
	CurrentCheckpoint     *Checkpoint     `json:"current_checkpoint"`
	Bridge                sysvalset.Stats `json:"bridge"`
}

type Randomness struct {
	Mix              string `json:"mix"`
	CommitsNextEpoch uint64 `json:"commits_for_next_epoch"`
	CommitsThisEpoch uint64 `json:"commits_this_epoch"`
	RevealsThisEpoch uint16 `json:"reveals_this_epoch"`
}

type Validator struct {
	ID               uint64 `json:"id"`
	Operator         string `json:"operator"`
	Duty             string `json:"duty_address"`
	Status           string `json:"status"`
	Seated           bool   `json:"seated"`
	Tombstoned       bool   `json:"tombstoned"`
	ConsPubKey       string `json:"cons_pub_key"`
	ConsAddress      string `json:"cons_address"`
	Bond             string `json:"bond"`
	ActivationEpoch  uint32 `json:"activation_epoch"`
	ActiveSince      uint64 `json:"active_since_height"`
	JailedUntilEpoch uint32 `json:"jailed_until_epoch,omitempty"`
	UnbondEndHeight  uint64 `json:"unbond_end_height,omitempty"`
	ReadyForEpoch    uint32 `json:"ready_for_epoch,omitempty"`
	SignedThisEpoch  uint32 `json:"signed_this_epoch"`
	AccruedRewards   string `json:"accrued_rewards,omitempty"`
}

type ValidatorPage struct {
	Validators []Validator `json:"validators"`
	Total      uint64      `json:"total_registered"`
	NextFrom   uint64      `json:"next_from,omitempty"`
}

type Committee struct {
	Epoch          uint32      `json:"epoch"`
	BlocksInEpoch  uint32      `json:"blocks_recorded_in_epoch"`
	Members        []Validator `json:"members"`
	CometBFTSetLen int         `json:"cometbft_set_size"`
}

type Rewards struct {
	FreeReserve       string `json:"free_reserve"`
	ReserveBalance    string `json:"reserve_balance"`
	UnclaimedAccrued  string `json:"unclaimed_accrued"`
	PerCheckpoint     string `json:"attester_budget_per_checkpoint"`
	AttesterRemaining string `json:"attester_pot_remaining"`
	ReleasePerEpoch   string `json:"release_rate_ppb_per_epoch"`
}

type Supply struct {
	Denom       string `json:"denom"`
	Total       string `json:"total"`
	Reserve     string `json:"reserve"`
	Bonded      string `json:"bonded"`
	Circulating string `json:"circulating"`
}

// ------------------------------------------------------------------ queries

func (s *Service) ChainInfo() (*ChainInfo, error) {
	v, err := s.cached("chain", func(ctx sdk.Context, h int64) (any, error) {
		p := s.SV.GetParams(ctx)
		return &ChainInfo{
			Name: config.ChainName, Network: config.NetworkName(s.EVMChainID), ChainID: s.ChainID, EVMChainID: s.EVMChainID,
			Symbol: config.Symbol, Denom: config.BaseDenom, Decimals: config.Decimals,
			Height: h, BlockTime: ctx.BlockTime().UTC().Format("2006-01-02T15:04:05Z"),
			EpochLength: p.EpochLength, FinInterval: p.FinInterval, CommitteeMax: p.MaxSize, MaxChange: p.MaxChange,
			Bond: "100000000000000000000000",
			Contracts: Contracts{sysabi.Staking.Hex(), sysabi.Committee.Hex(), sysabi.Random.Hex(), sysabi.Finality.Hex(), sysabi.Reserve.Hex(),
				"0x0000000000000000000000000000000000000E25"},
		}, nil
	})
	return as[*ChainInfo](v, err)
}

func (s *Service) Consensus() (*Consensus, error) {
	v, err := s.cached("consensus", func(ctx sdk.Context, h int64) (any, error) {
		p := s.SV.GetParams(ctx)
		c := &Consensus{Height: h, CommitteeMaxSize: p.MaxSize, Bridge: s.SV.GetStats(ctx)}
		c.EpochStartHeight = h / p.EpochLength * p.EpochLength
		c.NextEpochHeight = c.EpochStartHeight + p.EpochLength
		var err error
		get := func(to common.Address, a abi.ABI, m string, args ...any) []any {
			if err != nil {
				return nil
			}
			var out []any
			out, err = s.call(ctx, to, a, m, args...)
			return out
		}
		e := get(sysabi.Committee, sysabi.CommitteeABI, "currentEpoch")
		if err != nil {
			return nil, err
		}
		c.Epoch = e[0].(uint32)
		c.BlocksRecordedInEpoch = first[uint32](get(sysabi.Staking, sysabi.StakingABI, "epochBlocks", c.Epoch))
		c.CommitteeSize = int(first[*big.Int](get(sysabi.Committee, sysabi.CommitteeABI, "committeeSize")).Int64())
		c.ActiveValidators = first[uint32](get(sysabi.Staking, sysabi.StakingABI, "activeCount"))
		c.TotalRegistered = first[uint64](get(sysabi.Staking, sysabi.StakingABI, "lastId"))
		if q := get(sysabi.Staking, sysabi.StakingABI, "queueLengths"); q != nil {
			c.PendingActivations, c.PendingExits = q[0].(*big.Int).Uint64(), q[1].(*big.Int).Uint64()
		}
		c.ReadyForNextDraw = first[*big.Int](get(sysabi.Staking, sysabi.StakingABI, "readyLength", c.Epoch+1)).Uint64()
		if d := get(sysabi.Committee, sysabi.CommitteeABI, "lastDraw"); d != nil {
			c.LastDraw = Draw{Epoch: d[0].(uint32), Seed: hex32(d[1].([32]byte)), Added: d[2].([]uint64)}
		}
		c.Randomness.Mix = hex32(first[[32]byte](get(sysabi.Random, sysabi.RandomABI, "mix")))
		c.Randomness.CommitsNextEpoch = first[*big.Int](get(sysabi.Random, sysabi.RandomABI, "committerCount", c.Epoch+1)).Uint64()
		c.Randomness.CommitsThisEpoch = first[*big.Int](get(sysabi.Random, sysabi.RandomABI, "committerCount", c.Epoch)).Uint64()
		c.Randomness.RevealsThisEpoch = first[uint16](get(sysabi.Random, sysabi.RandomABI, "revealCount", c.Epoch))
		if f := get(sysabi.Finality, sysabi.FinalityABI, "lastFinalized"); f != nil {
			c.LastFinalizedHeight, c.LastFinalizedHash = f[0].(uint64), hex32(f[1].([32]byte))
			if c.LastFinalizedHeight > 0 {
				c.FinalityLagBlocks = h - int64(c.LastFinalizedHeight)
			}
		}
		if err != nil {
			return nil, err
		}
		if cp := uint64((h - 1) / p.FinInterval * p.FinInterval); cp > 0 {
			if c.CurrentCheckpoint, err = s.checkpoint(ctx, cp, p); errors.Is(err, ErrNotFound) {
				err = nil
			}
		}
		return c, err
	})
	return as[*Consensus](v, err)
}

func (s *Service) Committee() (*Committee, error) {
	v, err := s.cached("committee", func(ctx sdk.Context, _ int64) (any, error) {
		out, err := s.call(ctx, sysabi.Committee, sysabi.CommitteeABI, "getCommittee")
		if err != nil {
			return nil, err
		}
		e, err := s.call(ctx, sysabi.Committee, sysabi.CommitteeABI, "currentEpoch")
		if err != nil {
			return nil, err
		}
		epoch := e[0].(uint32)
		blocks, err := s.call(ctx, sysabi.Staking, sysabi.StakingABI, "epochBlocks", epoch)
		if err != nil {
			return nil, err
		}
		c := &Committee{Epoch: epoch, BlocksInEpoch: blocks[0].(uint32), CometBFTSetLen: len(s.SV.GetSet(ctx))}
		for _, id := range out[0].([]uint64) {
			v, err := s.validator(ctx, id, epoch, false)
			if err != nil {
				return nil, err
			}
			c.Members = append(c.Members, *v)
		}
		return c, nil
	})
	return as[*Committee](v, err)
}

// Validators pages by id: from (default 1), limit (max 200), optional status filter
// (applied within the page; follow next_from to continue).
func (s *Service) Validators(from, limit uint64, status string) (*ValidatorPage, error) {
	if limit == 0 || limit > MaxPage {
		limit = MaxPage
	}
	if from == 0 {
		from = 1
	}
	status = strings.ToLower(status)
	v, err := s.cached(fmt.Sprintf("vals/%d/%d/%s", from, limit, status), func(ctx sdk.Context, _ int64) (any, error) {
		e, err := s.call(ctx, sysabi.Committee, sysabi.CommitteeABI, "currentEpoch")
		if err != nil {
			return nil, err
		}
		out, err := s.call(ctx, sysabi.Staking, sysabi.StakingABI, "getValidators", from, limit)
		if err != nil {
			return nil, err
		}
		last, err := s.call(ctx, sysabi.Staking, sysabi.StakingABI, "lastId")
		if err != nil {
			return nil, err
		}
		var vals []sysabi.Validator
		if err := convert(out[1], &vals); err != nil {
			return nil, err
		}
		ids, signed := out[0].([]uint64), out[2].([]uint32)
		page := &ValidatorPage{Validators: []Validator{}, Total: last[0].(uint64)}
		for i := range vals {
			v := toValidator(ids[i], vals[i], e[0].(uint32))
			v.SignedThisEpoch = signed[i]
			if status == "" || v.Status == status {
				page.Validators = append(page.Validators, v)
			}
		}
		if n := from + uint64(len(ids)); n <= page.Total && len(ids) > 0 {
			page.NextFrom = n
		}
		return page, nil
	})
	return as[*ValidatorPage](v, err)
}

// Validator looks up by numeric id, operator address (0x…) or consensus address (0x…, CometBFT).
func (s *Service) Validator(key string) (*Validator, error) {
	v, err := s.cached("val/"+strings.ToLower(key), func(ctx sdk.Context, _ int64) (any, error) {
		id, err := s.resolve(ctx, key)
		if err != nil {
			return nil, err
		}
		e, err := s.call(ctx, sysabi.Committee, sysabi.CommitteeABI, "currentEpoch")
		if err != nil {
			return nil, err
		}
		return s.validator(ctx, id, e[0].(uint32), true)
	})
	return as[*Validator](v, err)
}

func (s *Service) resolve(ctx sdk.Context, key string) (uint64, error) {
	var id uint64
	if _, err := fmt.Sscan(key, &id); err == nil && !strings.HasPrefix(key, "0x") {
		return id, nil
	}
	if !common.IsHexAddress(key) {
		return 0, fmt.Errorf("%w: want a validator id or 0x address", ErrNotFound)
	}
	a := common.HexToAddress(key)
	for _, m := range []string{"idOfOperator", "idOfConsAddr"} {
		out, err := s.call(ctx, sysabi.Staking, sysabi.StakingABI, m, a)
		if err != nil {
			return 0, err
		}
		if id = out[0].(uint64); id != 0 {
			return id, nil
		}
	}
	return 0, ErrNotFound
}

func (s *Service) validator(ctx sdk.Context, id uint64, epoch uint32, withRewards bool) (*Validator, error) {
	out, err := s.call(ctx, sysabi.Staking, sysabi.StakingABI, "getValidator", id)
	if err != nil {
		return nil, err
	}
	var raw sysabi.Validator
	if err := convert(out[0], &raw); err != nil {
		return nil, err
	}
	if raw.Operator == (common.Address{}) {
		return nil, ErrNotFound
	}
	v := toValidator(id, raw, epoch)
	if withRewards {
		r, err := s.call(ctx, sysabi.Reserve, sysabi.ReserveABI, "accrued", id)
		if err != nil {
			return nil, err
		}
		v.AccruedRewards = r[0].(*big.Int).String()
	}
	return &v, nil
}

func toValidator(id uint64, r sysabi.Validator, epoch uint32) Validator {
	v := Validator{
		ID: id, Operator: r.Operator.Hex(), Duty: r.Duty.Hex(), Status: sysabi.StatusName(r.Status), Seated: r.Seated, Tombstoned: r.Tombstoned,
		ConsPubKey: hex32(r.ConsPubKey), ConsAddress: common.BytesToAddress(sysvalset.ConsAddr(r.ConsPubKey[:])).Hex(),
		Bond: r.Bond.String(), ActivationEpoch: r.ActivationEpoch, ActiveSince: r.ActiveSince,
		JailedUntilEpoch: r.JailedUntilEpoch, UnbondEndHeight: r.UnbondEndHeight,
	}
	if r.ReadyEpoch > epoch {
		v.ReadyForEpoch = r.ReadyEpoch
	}
	if r.SignEpoch == epoch {
		v.SignedThisEpoch = r.SignCount
	}
	return v
}

func (s *Service) Checkpoint(h uint64) (*Checkpoint, error) {
	v, err := s.cached(fmt.Sprintf("cp/%d", h), func(ctx sdk.Context, _ int64) (any, error) {
		return s.checkpoint(ctx, h, s.SV.GetParams(ctx))
	})
	return as[*Checkpoint](v, err)
}

// Checkpoints lists up to limit (max 50) newest checkpoints still stored (older ones are pruned
// on chain, except the last finalized).
func (s *Service) Checkpoints(limit int) ([]*Checkpoint, error) {
	if limit <= 0 || limit > 50 {
		limit = 50
	}
	v, err := s.cached(fmt.Sprintf("cps/%d", limit), func(ctx sdk.Context, h int64) (any, error) {
		p := s.SV.GetParams(ctx)
		out := []*Checkpoint{}
		for cp := (h - 1) / p.FinInterval * p.FinInterval; cp > 0 && len(out) < limit; cp -= p.FinInterval {
			c, err := s.checkpoint(ctx, uint64(cp), p)
			if errors.Is(err, ErrNotFound) {
				break // pruned or never opened
			}
			if err != nil {
				return nil, err
			}
			out = append(out, c)
		}
		return out, nil
	})
	return as[[]*Checkpoint](v, err)
}

func (s *Service) checkpoint(ctx sdk.Context, h uint64, p sysvalset.Params) (*Checkpoint, error) {
	out, err := s.call(ctx, sysabi.Finality, sysabi.FinalityABI, "checkpoint", h)
	if err != nil {
		return nil, err
	}
	var cp struct {
		Hash        [32]byte
		Eligible    uint32
		AttestCount uint32
		IsFinal     bool
		Budget      *big.Int
	}
	if err := convert(out[0], &cp); err != nil {
		return nil, err
	}
	if cp.Hash == ([32]byte{}) {
		if fin := uint64(p.FinInterval); fin > 0 && (h == 0 || h%fin != 0) {
			return nil, fmt.Errorf("%w: checkpoints are at multiples of %d (e.g. %d)", ErrNotFound, fin, max(fin, h/fin*fin))
		}
		return nil, fmt.Errorf("%w: checkpoint %d not opened yet, or pruned (the contract keeps the last 2 and the last finalized; see /checkpoints)", ErrNotFound, h)
	}
	return &Checkpoint{Height: h, Hash: hex32(cp.Hash), Eligible: cp.Eligible, Attestations: cp.AttestCount,
		QuorumNeeded: cp.Eligible*2/3 + 1, Final: cp.IsFinal, Budget: cp.Budget.String(), WindowEnd: h + uint64(p.FinInterval)}, nil
}

func (s *Service) Rewards() (*Rewards, error) {
	v, err := s.cached("rewards", func(ctx sdk.Context, _ int64) (any, error) {
		r := &Rewards{ReleasePerEpoch: "12027"}
		for m, dst := range map[string]*string{"freeReserve": &r.FreeReserve, "totalAccrued": &r.UnclaimedAccrued, "perCheckpoint": &r.PerCheckpoint, "attesterRemaining": &r.AttesterRemaining} {
			out, err := s.call(ctx, sysabi.Reserve, sysabi.ReserveABI, m)
			if err != nil {
				return nil, err
			}
			*dst = out[0].(*big.Int).String()
		}
		r.ReserveBalance = s.Bank.GetBalance(ctx, sysabi.Reserve.Bytes(), config.BaseDenom).Amount.String()
		return r, nil
	})
	return as[*Rewards](v, err)
}

func (s *Service) Supply() (*Supply, error) {
	v, err := s.cached("supply", func(ctx sdk.Context, _ int64) (any, error) {
		total := s.Bank.GetSupply(ctx, config.BaseDenom).Amount
		res := s.Bank.GetBalance(ctx, sysabi.Reserve.Bytes(), config.BaseDenom).Amount
		bonded := s.Bank.GetBalance(ctx, sysabi.Staking.Bytes(), config.BaseDenom).Amount
		return &Supply{Denom: config.BaseDenom, Total: total.String(), Reserve: res.String(), Bonded: bonded.String(),
			Circulating: total.Sub(res).Sub(bonded).String()}, nil
	})
	return as[*Supply](v, err)
}

// ------------------------------------------------------------------ helpers

func hex32(b [32]byte) string { return "0x" + common.Bytes2Hex(b[:]) }

func first[T any](out []any) T {
	var zero T
	if len(out) == 0 {
		return zero
	}
	v, _ := out[0].(T)
	return v
}

func as[T any](v any, err error) (T, error) {
	var zero T
	if err != nil {
		return zero, err
	}
	return v.(T), nil
}

// convert copies an ABI-decoded tuple (anonymous struct) into a named struct with the same fields.
func convert(src any, dst any) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("abi convert: %v", r)
		}
	}()
	abi.ConvertType(src, dst) // fills dst (pointer) field by field; panics on layout mismatch
	return nil
}
