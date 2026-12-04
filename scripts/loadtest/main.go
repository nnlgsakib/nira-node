// loadtest sends value transfers (or ERC-20 transfers with --erc20) from many funded keys at a
// fixed rate and reports throughput and inclusion latency. Usage:
//
//	go run ./scripts/loadtest --rpc http://127.0.0.1:8545 --key <funded hex key> --tps 200 --duration 2m [--erc20]
package main

import (
	"context"
	"crypto/ecdsa"
	"flag"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ethereum/go-ethereum"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/ethclient"
	gethrpc "github.com/ethereum/go-ethereum/rpc"
)

func main() {
	rpc := flag.String("rpc", "http://127.0.0.1:8545", "JSON-RPC endpoint")
	keyHex := flag.String("key", "", "funded private key (hex), pays the senders")
	tps := flag.Int("tps", 100, "target transactions per second")
	senders := flag.Int("senders", 50, "parallel sender accounts")
	dur := flag.Duration("duration", time.Minute, "test length")
	erc20 := flag.Bool("erc20", false, "send ERC-20 transfers of a freshly deployed token instead of value transfers")
	flag.Parse()
	ctx := context.Background()
	// keep connections alive: the default client keeps 2 idle, and fresh dials exhaust ports
	rc, err := gethrpc.DialOptions(ctx, *rpc, gethrpc.WithHTTPClient(&http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 512}}))
	must(err)
	c := ethclient.NewClient(rc)
	funder, err := crypto.HexToECDSA(*keyHex)
	must(err)
	chainID, err := c.ChainID(ctx)
	must(err)
	signer := types.LatestSignerForChainID(chainID)
	tip := big.NewInt(1e9)
	fee := func() *big.Int {
		h, err := c.HeaderByNumber(ctx, nil)
		must(err)
		return new(big.Int).Add(new(big.Int).Mul(h.BaseFee, big.NewInt(2)), tip)
	}

	// fund senders
	keys := make([]*ecdsa.PrivateKey, *senders)
	from := crypto.PubkeyToAddress(funder.PublicKey)
	nonce, err := c.PendingNonceAt(ctx, from)
	must(err)
	each := new(big.Int).Mul(big.NewInt(10), big.NewInt(1e18))
	var last common.Hash
	send := func(to *common.Address, value *big.Int, gas uint64, data []byte) {
		tx, _ := types.SignNewTx(funder, signer, &types.DynamicFeeTx{ChainID: chainID, Nonce: nonce, GasTipCap: tip, GasFeeCap: fee(), Gas: gas, To: to, Value: value, Data: data})
		must(c.SendTransaction(ctx, tx))
		nonce++
		last = tx.Hash()
	}
	var token common.Address
	if *erc20 {
		token = crypto.CreateAddress(from, nonce)
		send(nil, new(big.Int), 500_000, common.FromHex(tokenCode))
		must(waitErr(ctx, c, last))
		log.Printf("token deployed at %s", token)
	}
	for i := range keys {
		keys[i], _ = crypto.GenerateKey()
		to := crypto.PubkeyToAddress(keys[i].PublicKey)
		send(&to, each, 21000, nil)
		if *erc20 {
			send(&token, new(big.Int), 80_000, transferData(to, big.NewInt(1e18)))
		}
	}
	must(waitErr(ctx, c, last))
	log.Printf("funded %d senders", len(keys))
	tokenBal := func() *big.Int {
		out, err := c.CallContract(ctx, ethereum.CallMsg{To: &token, Data: append(common.FromHex("0x70a08231"), common.LeftPadBytes(from.Bytes(), 32)...)}, nil)
		must(err)
		return new(big.Int).SetBytes(out)
	}
	var bal0 *big.Int
	if *erc20 {
		bal0 = tokenBal()
	}

	start, _ := c.BlockNumber(ctx)
	var sent, failed atomic.Int64
	var mu sync.Mutex
	errs := map[string]int{}
	var lat []time.Duration
	perSender := time.Duration(float64(time.Second) * float64(*senders) / float64(*tps))
	deadline := time.Now().Add(*dur)
	var wg sync.WaitGroup
	for _, k := range keys {
		wg.Add(1)
		go func(k *ecdsa.PrivateKey) {
			defer wg.Done()
			addr := crypto.PubkeyToAddress(k.PublicKey)
			n, err := c.PendingNonceAt(ctx, addr)
			must(err)
			feeCap := fee()
			for t := time.NewTicker(perSender); time.Now().Before(deadline); <-t.C {
				txd := &types.DynamicFeeTx{ChainID: chainID, Nonce: n, GasTipCap: tip, GasFeeCap: feeCap, Gas: 21000, To: &addr, Value: big.NewInt(1)}
				if *erc20 { // transfer 1 unit to the funder: two balance slots written per tx
					txd.To, txd.Value, txd.Gas, txd.Data = &token, new(big.Int), 60_000, transferData(from, big.NewInt(1))
				}
				tx, _ := types.SignNewTx(k, signer, txd)
				t0 := time.Now()
				if err := c.SendTransaction(ctx, tx); err != nil {
					failed.Add(1)
					mu.Lock()
					errs[err.Error()]++
					mu.Unlock()
					if m, err := c.PendingNonceAt(ctx, addr); err == nil {
						n = m
					}
					continue
				}
				n++
				sent.Add(1)
				if n%10 == 0 { // sample inclusion latency
					go func(h common.Hash) {
						if waitReceipt(ctx, c, h) {
							mu.Lock()
							lat = append(lat, time.Since(t0))
							mu.Unlock()
						}
					}(tx.Hash())
				}
			}
		}(k)
	}
	wg.Wait()
	time.Sleep(10 * time.Second) // drain
	end, _ := c.BlockNumber(ctx)
	var included, gas uint64
	var t0, t1 uint64
	for b := start + 1; b <= end; b++ {
		blk, err := c.BlockByNumber(ctx, new(big.Int).SetUint64(b))
		must(err)
		included += uint64(len(blk.Transactions()))
		gas += blk.GasUsed()
		if b == start+1 {
			t0 = blk.Time()
		}
		t1 = blk.Time()
	}
	span := float64(t1 - t0)
	if span == 0 {
		span = 1
	}
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	q := func(p float64) time.Duration {
		if len(lat) == 0 {
			return 0
		}
		return lat[int(p*float64(len(lat)-1))]
	}
	fmt.Printf("sent %d, rejected %d, included %d in blocks %d..%d (%.0fs)\n", sent.Load(), failed.Load(), included, start+1, end, span)
	fmt.Printf("throughput %.1f tx/s, %.2f Mgas/s; inclusion latency p50 %v p95 %v p99 %v (n=%d)\n",
		float64(included)/span, float64(gas)/span/1e6, q(.5), q(.95), q(.99), len(lat))
	if *erc20 { // every successful transfer moved 1 unit to the funder
		fmt.Println("erc20 transfers applied:", new(big.Int).Sub(tokenBal(), bal0))
	}
	for e, n := range errs {
		fmt.Println("rejected", n, "x:", e)
	}
}

// transferData is the calldata of transfer(to, v).
func transferData(to common.Address, v *big.Int) []byte {
	return append(append(common.FromHex("0xa9059cbb"), common.LeftPadBytes(to.Bytes(), 32)...), common.LeftPadBytes(v.Bytes(), 32)...)
}

// waitErr waits for a receipt and fails if the transaction reverted.
func waitErr(ctx context.Context, c *ethclient.Client, h common.Hash) error {
	for i := 0; i < 120; i++ {
		if r, err := c.TransactionReceipt(ctx, h); err == nil && r != nil {
			if r.Status != types.ReceiptStatusSuccessful {
				return fmt.Errorf("tx %s reverted", h)
			}
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return fmt.Errorf("tx %s not included", h)
}

func waitReceipt(ctx context.Context, c *ethclient.Client, h common.Hash) bool {
	for i := 0; i < 120; i++ {
		if r, err := c.TransactionReceipt(ctx, h); err == nil && r != nil {
			return true
		}
		time.Sleep(500 * time.Millisecond)
	}
	return false
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
