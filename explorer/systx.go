package explorer

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	cmtrpctypes "github.com/cometbft/cometbft/rpc/core/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/eth/filters"
	gethrpc "github.com/ethereum/go-ethereum/rpc"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/server"
	"github.com/cosmos/cosmos-sdk/types/bech32"
	evmrpc "github.com/cosmos/evm/rpc"
	"github.com/cosmos/evm/rpc/backend"
	evmfilters "github.com/cosmos/evm/rpc/namespaces/ethereum/eth/filters"
	"github.com/cosmos/evm/rpc/stream"
	rpctypes "github.com/cosmos/evm/rpc/types"

	"nira/sysabi"
	"nira/x/sysvalset"
)

// System transactions in JSON-RPC (BSC-style): bridge system calls that emitted events and
// validator duties run inside BeginBlock/EndBlock, not as EVM transactions, so stock JSON-RPC
// never shows them. The keeper records each as a FinalizeBlock event (sysabi.EventSystemTx); these
// namespaces append them to blocks, receipts, logs and traces, after the block's EVM transactions.
//
// Enable after the stock namespaces (later registrations replace methods of the same name):
//
//	json-rpc.api = "eth,net,web3,txpool,nira,nirasys"            # + "debug,nirasysdebug" for tracing
//
// Hash: "NIRASYS\x01" ‖ height (8 bytes) ‖ index (4 bytes) ‖ 12 zero bytes: a lookup needs no
// index, and a collision with a keccak hash needs a 64-bit prefix match. Gas price, value and
// nonce are 0; v, r, s are 0 (not signed: authorized by consensus).
const (
	SysNamespace      = "nirasys"
	SysDebugNamespace = "nirasysdebug"
)

var sysMagic = []byte("NIRASYS\x01")

func init() {
	for ns, mk := range map[string]func(*server.Context, client.Context, *stream.RPCStream, backend.BackendI) []gethrpc.API{
		SysNamespace: func(sc *server.Context, cc client.Context, st *stream.RPCStream, b backend.BackendI) []gethrpc.API {
			fb, ok := b.(evmfilters.Backend) // the concrete backend serves the stock filter API too
			if !ok {
				panic("nirasys: JSON-RPC backend does not implement the filter backend")
			}
			return []gethrpc.API{{Namespace: "eth", Version: "1.0", Public: true,
				Service: &SysEthAPI{sysTxs: &sysTxs{b: b, cc: cc}, fb: fb, filters: evmfilters.NewPublicAPI(sc.Logger, cc, st, fb), genFile: sc.Config.GenesisFile()}}}
		},
		SysDebugNamespace: func(_ *server.Context, cc client.Context, _ *stream.RPCStream, b backend.BackendI) []gethrpc.API {
			return []gethrpc.API{{Namespace: "debug", Version: "1.0", Public: true, Service: &SysDebugAPI{&sysTxs{b: b, cc: cc}}}}
		},
	} {
		if err := evmrpc.RegisterAPINamespace(ns, mk); err != nil {
			panic(err)
		}
	}
}

func SysTxHash(height int64, index int) common.Hash {
	var h common.Hash
	copy(h[:], sysMagic)
	binary.BigEndian.PutUint64(h[8:], uint64(height))
	binary.BigEndian.PutUint32(h[16:], uint32(index))
	return h
}

func parseSysTxHash(h common.Hash) (height int64, index int, ok bool) {
	if !bytes.Equal(h[:8], sysMagic) || [12]byte(h[20:]) != [12]byte{} {
		return 0, 0, false
	}
	return int64(binary.BigEndian.Uint64(h[8:])), int(binary.BigEndian.Uint32(h[16:])), true
}

type sysTxs struct {
	b  backend.BackendI
	cc client.Context
}

// sysBlock: the system transactions of one block and where they start after the EVM ones.
type sysBlock struct {
	height  int64
	hash    common.Hash
	txs     []sysabi.SystemTx
	txBase  int    // EVM transactions in the block
	logBase int    // EVM logs in the block
	gasBase uint64 // EVM gas used in the block
}

func (s *sysTxs) load(ctx context.Context, height int64) (*sysBlock, error) {
	res, err := s.cc.Client.BlockResults(ctx, &height)
	if err != nil {
		return nil, err
	}
	sb := &sysBlock{height: height}
	for _, ev := range res.FinalizeBlockEvents {
		if ev.Type != sysabi.EventSystemTx {
			continue
		}
		for _, a := range ev.Attributes {
			var tx sysabi.SystemTx
			if a.Key == "tx" && json.Unmarshal([]byte(a.Value), &tx) == nil {
				sb.txs = append(sb.txs, tx)
			}
		}
	}
	if len(sb.txs) == 0 {
		return sb, nil
	}
	blk, err := s.b.CometBlockByNumber(ctx, rpctypes.BlockNumber(height))
	if err != nil || blk == nil || blk.Block == nil {
		return nil, fmt.Errorf("block %d: %v", height, err)
	}
	sb.hash = common.BytesToHash(blk.Block.Hash())
	sb.txBase = len(s.b.EthMsgsFromCometBlock(ctx, blk, res))
	logs, err := s.b.GetLogsByHeight(ctx, &height)
	if err != nil {
		return nil, err
	}
	for _, l := range logs {
		sb.logBase += len(l)
	}
	if hdr, err := s.b.HeaderByNumber(ctx, rpctypes.BlockNumber(height)); err == nil {
		sb.gasBase = hdr.GasUsed
	}
	return sb, nil
}

func (sb *sysBlock) logs(i int) []*ethtypes.Log {
	n := sb.logBase
	for k := 0; k < i; k++ {
		n += len(sb.txs[k].Logs)
	}
	out := make([]*ethtypes.Log, len(sb.txs[i].Logs))
	for k, l := range sb.txs[i].Logs {
		out[k] = &ethtypes.Log{Address: l.Address, Topics: l.Topics, Data: l.Data, BlockNumber: uint64(sb.height),
			TxHash: SysTxHash(sb.height, i), TxIndex: uint(sb.txBase + i), BlockHash: sb.hash, Index: uint(n + k)}
	}
	return out
}

func (sb *sysBlock) tx(i int, chainID *hexutil.Big) map[string]interface{} {
	t := sb.txs[i]
	return map[string]interface{}{
		"blockHash": sb.hash, "blockNumber": hexutil.Uint64(sb.height), "transactionIndex": hexutil.Uint64(sb.txBase + i),
		"hash": SysTxHash(sb.height, i), "from": t.From, "to": t.To, "input": t.Input, "gas": t.GasUsed,
		"gasPrice": hexutil.Big{}, "value": hexutil.Big{}, "nonce": hexutil.Uint64(0), "type": hexutil.Uint64(0),
		"chainId": chainID, "v": hexutil.Big{}, "r": hexutil.Big{}, "s": hexutil.Big{},
	}
}

func (sb *sysBlock) receipt(i int) map[string]interface{} {
	cum := sb.gasBase
	for k := 0; k <= i; k++ {
		cum += uint64(sb.txs[k].GasUsed)
	}
	logs := sb.logs(i)
	t := sb.txs[i]
	return map[string]interface{}{
		"blockHash": sb.hash, "blockNumber": hexutil.Uint64(sb.height), "transactionIndex": hexutil.Uint64(sb.txBase + i),
		"transactionHash": SysTxHash(sb.height, i), "from": t.From, "to": t.To, "contractAddress": nil,
		"gasUsed": t.GasUsed, "cumulativeGasUsed": hexutil.Uint64(cum), "effectiveGasPrice": hexutil.Big{},
		"status": hexutil.Uint64(1), "type": hexutil.Uint64(0), "logs": logs, "logsBloom": ethtypes.CreateBloom(&ethtypes.Receipt{Logs: logs}),
	}
}

// byHash resolves a system transaction hash to its block, or nil if h is not one.
func (s *sysTxs) byHash(ctx context.Context, h common.Hash) (*sysBlock, int, error) {
	height, i, ok := parseSysTxHash(h)
	if !ok {
		return nil, 0, nil
	}
	sb, err := s.load(ctx, height)
	if err != nil || i >= len(sb.txs) {
		return nil, 0, err
	}
	return sb, i, nil
}

func heightOf(m map[string]interface{}) (int64, bool) {
	switch n := m["number"].(type) {
	case hexutil.Big:
		return n.ToInt().Int64(), true
	case *hexutil.Big:
		return n.ToInt().Int64(), true
	case hexutil.Uint64:
		return int64(n), true
	}
	return 0, false
}

// retryLatest: right after a commit the EVM indexer may not have the newest block yet
// ("tx not found"); a request for the head waits briefly instead of failing.
func retryLatest[T any](tag bool, f func() (T, error)) (T, error) {
	v, err := f()
	for i := 0; tag && err != nil && strings.Contains(err.Error(), "not found") && i < 5; i++ {
		time.Sleep(100 * time.Millisecond)
		v, err = f()
	}
	return v, err
}

// ------------------------------------------------------------------ eth

type SysEthAPI struct {
	*sysTxs
	fb      evmfilters.Backend
	filters *evmfilters.PublicFilterAPI

	genFile string // the recovered chain's genesis: the state at the gap block
	genOnce sync.Once
	genBal  map[common.Address]*big.Int
	genErr  error
}

// A recovered chain starts at H+2 with an empty CometBFT parent; H+1 was never committed
// (finality §5). JSON-RPC serves H+1 as an empty gap block (parent: the halt block H) and makes it
// the parent of H+2, so block numbers and the hash chain stay contiguous for explorers and clients.
type gap struct {
	height int64       // H+1; -1: not a recovered chain
	hash   common.Hash // keccak256("nira-gap-block" ‖ height ‖ hash of H)
	parent common.Hash // hash of H
}

var recovered atomic.Pointer[gap]

func recoveryGap() *gap {
	if g := recovered.Load(); g != nil {
		return g
	}
	s, err := svc()
	if err != nil {
		return &gap{height: -1}
	}
	ctx, err := s.QueryCtx(s.LastHeight(), false)
	if err != nil {
		return &gap{height: -1} // not cached: the store may not be readable yet
	}
	g := &gap{height: -1}
	if r, ok := s.SV.GetRecovered(ctx); ok {
		g = newGap(r)
	}
	recovered.Store(g)
	return g
}

func newGap(r sysvalset.Recovered) *gap {
	h := r.FirstHeight - 1
	var n [8]byte
	binary.BigEndian.PutUint64(n[:], uint64(h))
	return &gap{h, crypto.Keccak256Hash([]byte("nira-gap-block"), n[:], r.Parent), common.BytesToHash(r.Parent)}
}

func (g *gap) is(n rpctypes.BlockNumber) bool { return g.height > 0 && int64(n) == g.height }
func (g *gap) isHash(h common.Hash) bool      { return g.height > 0 && h == g.hash }
func (g *gap) at(bnh rpctypes.BlockNumberOrHash) bool {
	return (bnh.BlockNumber != nil && g.is(*bnh.BlockNumber)) || (bnh.BlockHash != nil && g.isHash(*bnh.BlockHash))
}

// block: H+2's header with the gap's number, hash and parent, and no transactions.
func (a *SysEthAPI) gapBlock(ctx context.Context, g *gap) (map[string]interface{}, error) {
	next, err := a.b.GetBlockByNumber(ctx, rpctypes.BlockNumber(g.height+1), false)
	if err != nil || next == nil {
		return nil, err
	}
	b := make(map[string]interface{}, len(next))
	for k, v := range next {
		b[k] = v
	}
	b["number"] = hexutil.Big(*big.NewInt(g.height))
	b["hash"], b["parentHash"] = g.hash, g.parent
	b["miner"] = common.Address{} // no proposer
	b["transactions"] = []interface{}{}
	b["gasUsed"] = hexutil.Uint64(0)
	b["logsBloom"] = ethtypes.Bloom{}
	b["transactionsRoot"], b["receiptsRoot"] = ethtypes.EmptyRootHash, ethtypes.EmptyReceiptsHash
	return b, nil
}

func (a *SysEthAPI) withSys(ctx context.Context, blk map[string]interface{}, fullTx bool) (map[string]interface{}, error) {
	h, ok := heightOf(blk)
	if blk == nil || !ok {
		return blk, nil
	}
	if g := recoveryGap(); g.height > 0 && h == g.height+1 {
		blk["parentHash"] = g.hash
	}
	sb, err := a.load(ctx, h)
	if err != nil || len(sb.txs) == 0 {
		return blk, err
	}
	txs, _ := blk["transactions"].([]interface{})
	cid, _ := a.b.ChainID(ctx)
	for i := range sb.txs {
		if fullTx {
			txs = append(txs, sb.tx(i, cid))
		} else {
			txs = append(txs, SysTxHash(h, i))
		}
	}
	blk["transactions"] = txs
	return blk, nil
}

// GetBalance at the gap block: the state after H+1 is the state after H, the recovered chain's
// genesis state; the node holds no committed version for it, so read the genesis balances.
func (a *SysEthAPI) GetBalance(ctx context.Context, addr common.Address, bnh rpctypes.BlockNumberOrHash) (*hexutil.Big, error) {
	if !recoveryGap().at(bnh) {
		return a.b.GetBalance(ctx, addr, bnh)
	}
	a.genOnce.Do(func() { a.genBal, a.genErr = genesisBalances(a.genFile) })
	if a.genErr != nil {
		return nil, a.genErr
	}
	bal := new(big.Int)
	if v := a.genBal[addr]; v != nil {
		bal.Set(v)
	}
	return (*hexutil.Big)(bal), nil
}

// genesisBalances: EVM-denom bank balances of a genesis file, by address.
func genesisBalances(path string) (map[common.Address]*big.Int, error) {
	bz, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var g struct {
		AppState struct {
			EVM struct {
				Params struct {
					Denom string `json:"evm_denom"`
				} `json:"params"`
			} `json:"evm"`
			Bank struct {
				Balances []struct {
					Address string `json:"address"`
					Coins   []struct {
						Denom  string `json:"denom"`
						Amount string `json:"amount"`
					} `json:"coins"`
				} `json:"balances"`
			} `json:"bank"`
		} `json:"app_state"`
	}
	if err := json.Unmarshal(bz, &g); err != nil {
		return nil, fmt.Errorf("genesis %s: %w", path, err)
	}
	out := map[common.Address]*big.Int{}
	for _, b := range g.AppState.Bank.Balances {
		_, raw, err := bech32.DecodeAndConvert(b.Address)
		if err != nil {
			return nil, fmt.Errorf("genesis balance %s: %w", b.Address, err)
		}
		for _, c := range b.Coins {
			if c.Denom != g.AppState.EVM.Params.Denom {
				continue
			}
			v, ok := new(big.Int).SetString(c.Amount, 10)
			if !ok {
				return nil, fmt.Errorf("genesis balance %s: bad amount %q", b.Address, c.Amount)
			}
			out[common.BytesToAddress(raw)] = v
		}
	}
	return out, nil
}

func (a *SysEthAPI) GetBlockByNumber(ctx context.Context, n rpctypes.BlockNumber, fullTx bool) (map[string]interface{}, error) {
	if g := recoveryGap(); g.is(n) {
		return a.gapBlock(ctx, g)
	}
	blk, err := retryLatest(n < 0, func() (map[string]interface{}, error) { return a.b.GetBlockByNumber(ctx, n, fullTx) })
	if err != nil {
		return nil, err
	}
	return a.withSys(ctx, blk, fullTx)
}

func (a *SysEthAPI) GetBlockByHash(ctx context.Context, hash common.Hash, fullTx bool) (map[string]interface{}, error) {
	if g := recoveryGap(); g.isHash(hash) {
		return a.gapBlock(ctx, g)
	}
	blk, err := a.b.GetBlockByHash(ctx, hash, fullTx)
	if err != nil {
		return nil, err
	}
	return a.withSys(ctx, blk, fullTx)
}

func (a *SysEthAPI) GetBlockReceipts(ctx context.Context, bnh rpctypes.BlockNumberOrHash) ([]map[string]interface{}, error) {
	if recoveryGap().at(bnh) {
		return []map[string]interface{}{}, nil
	}
	tag := bnh.BlockNumber != nil && *bnh.BlockNumber < 0
	rs, err := retryLatest(tag, func() ([]map[string]interface{}, error) { return a.b.GetBlockReceipts(ctx, bnh) })
	if err != nil {
		return nil, err
	}
	n, err := a.b.BlockNumberFromComet(ctx, bnh)
	if err != nil {
		return rs, nil
	}
	if n < 0 { // tag: resolve against the receipts we got
		if len(rs) == 0 {
			return rs, nil
		}
		h, _ := rs[0]["blockNumber"].(hexutil.Uint64)
		n = rpctypes.BlockNumber(h)
	}
	sb, err := a.load(ctx, int64(n))
	if err != nil {
		return nil, err
	}
	for i := range sb.txs {
		rs = append(rs, sb.receipt(i))
	}
	return rs, nil
}

func (a *SysEthAPI) GetTransactionByHash(ctx context.Context, h common.Hash) (interface{}, error) {
	sb, i, err := a.byHash(ctx, h)
	if err != nil || sb == nil {
		if err != nil {
			return nil, err
		}
		return a.b.GetTransactionByHash(ctx, h)
	}
	cid, _ := a.b.ChainID(ctx)
	return sb.tx(i, cid), nil
}

func (a *SysEthAPI) GetTransactionReceipt(ctx context.Context, h common.Hash) (map[string]interface{}, error) {
	sb, i, err := a.byHash(ctx, h)
	if err != nil {
		return nil, err
	}
	if sb == nil {
		return a.b.GetTransactionReceipt(ctx, h)
	}
	return sb.receipt(i), nil
}

func (a *SysEthAPI) count(ctx context.Context, evm *hexutil.Uint, height int64) *hexutil.Uint {
	if evm == nil {
		return nil
	}
	sb, err := a.load(ctx, height)
	if err != nil {
		return evm
	}
	n := *evm + hexutil.Uint(len(sb.txs))
	return &n
}

var zero hexutil.Uint

func (a *SysEthAPI) GetBlockTransactionCountByNumber(ctx context.Context, n rpctypes.BlockNumber) *hexutil.Uint {
	if recoveryGap().is(n) {
		return &zero
	}
	blk, err := a.b.CometBlockByNumber(ctx, n)
	if err != nil || blk == nil || blk.Block == nil {
		return nil
	}
	return a.count(ctx, a.b.GetBlockTransactionCountByNumber(ctx, rpctypes.BlockNumber(blk.Block.Height)), blk.Block.Height)
}

func (a *SysEthAPI) GetBlockTransactionCountByHash(ctx context.Context, h common.Hash) *hexutil.Uint {
	if recoveryGap().isHash(h) {
		return &zero
	}
	blk, err := a.b.CometBlockByHash(ctx, h)
	if err != nil || blk == nil || blk.Block == nil {
		return nil
	}
	return a.count(ctx, a.b.GetBlockTransactionCountByHash(ctx, h), blk.Block.Height)
}

func (a *SysEthAPI) byIndex(ctx context.Context, blk *cmtrpctypes.ResultBlock, idx hexutil.Uint) (interface{}, error) {
	sb, err := a.load(ctx, blk.Block.Height)
	if err != nil {
		return nil, err
	}
	if i := int(idx) - sb.txBase; len(sb.txs) > 0 && i >= 0 && i < len(sb.txs) {
		cid, _ := a.b.ChainID(ctx)
		return sb.tx(i, cid), nil
	}
	return a.b.GetTransactionByBlockAndIndex(ctx, blk, idx)
}

func (a *SysEthAPI) GetTransactionByBlockNumberAndIndex(ctx context.Context, n rpctypes.BlockNumber, idx hexutil.Uint) (interface{}, error) {
	blk, err := a.b.CometBlockByNumber(ctx, n)
	if err != nil || blk == nil || blk.Block == nil {
		return nil, err
	}
	return a.byIndex(ctx, blk, idx)
}

func (a *SysEthAPI) GetTransactionByBlockHashAndIndex(ctx context.Context, h common.Hash, idx hexutil.Uint) (interface{}, error) {
	blk, err := a.b.CometBlockByHash(ctx, h)
	if err != nil || blk == nil || blk.Block == nil {
		return nil, err
	}
	return a.byIndex(ctx, blk, idx)
}

// GetLogs: the stock result plus the system transactions' logs in the same range, in block and
// log-index order. Same range cap as the stock filter.
func (a *SysEthAPI) GetLogs(ctx context.Context, crit filters.FilterCriteria) ([]*ethtypes.Log, error) {
	logs, err := retryLatest(crit.ToBlock == nil || crit.ToBlock.Int64() < 0, func() ([]*ethtypes.Log, error) { return a.filters.GetLogs(ctx, crit) })
	if err != nil {
		return nil, err
	}
	var from, to int64
	if crit.BlockHash != nil {
		blk, err := a.b.CometBlockByHash(ctx, *crit.BlockHash)
		if err != nil || blk == nil || blk.Block == nil {
			return logs, nil
		}
		from, to = blk.Block.Height, blk.Block.Height
	} else {
		head, err := a.b.BlockNumber(ctx)
		if err != nil {
			return nil, err
		}
		from, to = int64(head), int64(head)
		if crit.FromBlock != nil && crit.FromBlock.Int64() >= 0 {
			from = crit.FromBlock.Int64()
		}
		if crit.ToBlock != nil && crit.ToBlock.Int64() >= 0 {
			to = crit.ToBlock.Int64()
		}
		if cap := int64(a.fb.RPCBlockRangeCap()); cap > 0 && to-from > cap {
			return nil, fmt.Errorf("query block range %d exceeds the limit %d", to-from, cap)
		}
		if from < 1 {
			from = 1
		}
	}
	added := false
	for h := from; h <= to; h++ {
		sb, err := a.load(ctx, h)
		if err != nil {
			return nil, err
		}
		for i := range sb.txs {
			for _, l := range sb.logs(i) {
				if matchLog(l, crit) {
					logs, added = append(logs, l), true
				}
			}
		}
	}
	if added {
		sort.SliceStable(logs, func(i, j int) bool {
			if logs[i].BlockNumber != logs[j].BlockNumber {
				return logs[i].BlockNumber < logs[j].BlockNumber
			}
			return logs[i].Index < logs[j].Index
		})
	}
	if c := int(a.fb.RPCLogsCap()); c > 0 && len(logs) > c {
		return nil, fmt.Errorf("query returned more than %d results", c)
	}
	return logs, nil
}

func matchLog(l *ethtypes.Log, crit filters.FilterCriteria) bool {
	if len(crit.Addresses) > 0 {
		ok := false
		for _, a := range crit.Addresses {
			ok = ok || a == l.Address
		}
		if !ok {
			return false
		}
	}
	if len(crit.Topics) > len(l.Topics) {
		return false
	}
	for i, alts := range crit.Topics {
		if len(alts) == 0 {
			continue
		}
		ok := false
		for _, t := range alts {
			ok = ok || t == l.Topics[i]
		}
		if !ok {
			return false
		}
	}
	return true
}

// ------------------------------------------------------------------ debug

// SysDebugAPI: traces of system transactions are one call frame (callTracer format) with the inner
// calls that moved value (recorded by the node that executed the block; blocks executed by older
// binaries have none). Other tracers: not traceable.
type SysDebugAPI struct{ *sysTxs }

var errSysTrace = errors.New("system transaction: only callTracer is supported")

func callTracer(c *rpctypes.TraceConfig) bool { return c != nil && c.Tracer == "callTracer" }

func sysFrame(t sysabi.SystemTx) map[string]interface{} {
	f := map[string]interface{}{"type": "CALL", "from": t.From, "to": t.To, "input": t.Input, "output": "0x",
		"gas": t.GasUsed, "gasUsed": t.GasUsed, "value": "0x0"}
	if len(t.Calls) > 0 {
		calls := make([]map[string]interface{}, len(t.Calls))
		for i, c := range t.Calls {
			calls[i] = map[string]interface{}{"type": c.Type, "from": c.From, "to": c.To, "value": c.Value, "input": "0x", "output": "0x",
				"gas": c.Gas, "gasUsed": hexutil.Uint64(0)}
		}
		f["calls"] = calls
	}
	return f
}

func (a *SysDebugAPI) TraceTransaction(ctx context.Context, h common.Hash, c *rpctypes.TraceConfig) (interface{}, error) {
	sb, i, err := a.byHash(ctx, h)
	if err != nil {
		return nil, err
	}
	if sb == nil {
		return a.b.TraceTransaction(ctx, h, c)
	}
	if !callTracer(c) {
		return nil, errSysTrace
	}
	return sysFrame(sb.txs[i]), nil
}

// traceBlock returns geth's format ({txHash, result|error} per transaction), system ones last.
func (a *SysDebugAPI) traceBlock(ctx context.Context, blk *cmtrpctypes.ResultBlock, c *rpctypes.TraceConfig) ([]map[string]interface{}, error) {
	if blk.Block.Height == 0 {
		return nil, errors.New("genesis is not traceable")
	}
	n := rpctypes.BlockNumber(blk.Block.Height)
	res, err := a.b.TraceBlock(ctx, n, c, blk)
	if err != nil {
		return nil, err
	}
	eb, err := a.b.GetBlockByNumber(ctx, n, false)
	if err != nil {
		return nil, err
	}
	hashes, _ := eb["transactions"].([]interface{})
	out := make([]map[string]interface{}, 0, len(res))
	for i, r := range res {
		m := map[string]interface{}{"result": r.Result}
		if r.Error != "" {
			m = map[string]interface{}{"error": r.Error}
		}
		if i < len(hashes) {
			m["txHash"] = hashes[i]
		}
		out = append(out, m)
	}
	sb, err := a.load(ctx, blk.Block.Height)
	if err != nil {
		return nil, err
	}
	for i, t := range sb.txs {
		m := map[string]interface{}{"txHash": SysTxHash(sb.height, i), "result": sysFrame(t)}
		if !callTracer(c) {
			m = map[string]interface{}{"txHash": SysTxHash(sb.height, i), "error": errSysTrace.Error()}
		}
		out = append(out, m)
	}
	return out, nil
}

func (a *SysDebugAPI) TraceBlockByNumber(ctx context.Context, n rpctypes.BlockNumber, c *rpctypes.TraceConfig) ([]map[string]interface{}, error) {
	if recoveryGap().is(n) {
		return []map[string]interface{}{}, nil
	}
	blk, err := a.b.CometBlockByNumber(ctx, n)
	if err != nil || blk == nil || blk.Block == nil {
		return nil, fmt.Errorf("block %d not found: %v", n, err)
	}
	return a.traceBlock(ctx, blk, c)
}

func (a *SysDebugAPI) TraceBlockByHash(ctx context.Context, h common.Hash, c *rpctypes.TraceConfig) ([]map[string]interface{}, error) {
	if recoveryGap().isHash(h) {
		return []map[string]interface{}{}, nil
	}
	blk, err := a.b.CometBlockByHash(ctx, h)
	if err != nil || blk == nil || blk.Block == nil {
		return nil, fmt.Errorf("block %s not found: %v", h, err)
	}
	return a.traceBlock(ctx, blk, c)
}
