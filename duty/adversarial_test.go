package duty

import (
	"bytes"
	"crypto/ecdsa"
	"errors"
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"

	"nira/sysabi"
)

// commits returns n distinct duties from one key: each would pass simulation on its own.
func commits(t *testing.T, k *ecdsa.PrivateKey, cid *big.Int, until uint64, n int) [][]byte {
	out := make([][]byte, n)
	for i := range out {
		data := must(sysabi.RandomABI.Pack("commit", common.BigToHash(big.NewInt(int64(i+1)))))
		bz, err := Sign(k, cid, until, sysabi.Random, data)
		if err != nil {
			t.Fatal(err)
		}
		out[i] = bz
	}
	return out
}

// One duty key cannot fill the pool with distinct duties and crowd out other validators.
func TestPoolPerSignerCap(t *testing.T) {
	cid := big.NewInt(1)
	h := int64(10)
	p := &Pool{ChainID: cid, Height: func() int64 { return h }, Check: func(*Duty) error { return nil }}
	spam, _ := crypto.GenerateKey()
	for i, bz := range commits(t, spam, cid, 20, maxPerSigner+5) {
		err := p.Add(bz)
		if i < maxPerSigner && err != nil {
			t.Fatal(err)
		}
		if i >= maxPerSigner && !errors.Is(err, ErrFull) {
			t.Fatalf("duty %d from one signer admitted: %v", i, err)
		}
	}
	honest, _ := crypto.GenerateKey()
	if err := p.Add(commits(t, honest, cid, 20, 1)[0]); err != nil {
		t.Fatal("another validator must still get in:", err)
	}
	sel, _ := p.Select(11, 1<<20)
	if len(sel) != MaxPerSigner+1 {
		t.Fatalf("proposer must take at most %d per signer, took %d", MaxPerSigner, len(sel))
	}
	// included or expired duties free the signer's slots
	var inc []*Duty
	for _, bz := range sel {
		d, _ := Parse(bz, cid)
		inc = append(inc, d)
	}
	p.Update(11, inc)
	p.Update(20, nil)
	if err := p.Add(commits(t, spam, cid, 40, 1)[0]); err != nil {
		t.Fatal("slots must be released:", err)
	}
}

// Every committee member rejects a block that breaks the per-block limits.
func TestForBlockLimits(t *testing.T) {
	cid := big.NewInt(1)
	k, _ := crypto.GenerateKey()
	own := commits(t, k, cid, 20, MaxPerSigner+1)
	if _, ok := ForBlock(own[:MaxPerSigner], 10, cid); !ok {
		t.Fatal("MaxPerSigner duties from one key must be valid")
	}
	if _, ok := ForBlock(own, 10, cid); ok {
		t.Fatal("more than MaxPerSigner from one key must invalidate the block")
	}
	var many [][]byte
	for len(many) < MaxPerBlock+1 {
		kk, _ := crypto.GenerateKey()
		many = append(many, commits(t, kk, cid, 20, 1)...)
	}
	if _, ok := ForBlock(many[:MaxPerBlock], 10, cid); !ok {
		t.Fatal("MaxPerBlock duties must be valid")
	}
	if _, ok := ForBlock(many, 10, cid); ok {
		t.Fatal("more than MaxPerBlock must invalidate the block")
	}
	// malformed, oversized, far-future and wrong-chain duties
	bad := append(append([]byte{}, Magic...), make([]byte, 10)...)
	big1 := append(append([]byte{}, own[0]...), bytes.Repeat([]byte{1}, maxData)...)
	future := commits(t, k, cid, 10+TTL+1, 1)[0]
	other := commits(t, k, big.NewInt(2), 20, 1)[0]
	for name, bz := range map[string][]byte{"malformed": bad, "oversized": big1, "far future": future} {
		if _, ok := ForBlock([][]byte{bz}, 10, cid); ok {
			t.Fatalf("%s duty accepted", name)
		}
	}
	if d, ok := ForBlock([][]byte{other}, 10, cid); ok && len(d) == 1 && d[0].Signer == crypto.PubkeyToAddress(k.PublicKey) {
		t.Fatal("other-chain duty attributed to the signer")
	}
	// ordinary transactions are not duties and do not affect duty rules
	if d, ok := ForBlock([][]byte{{0x0a, 0x01}, own[0]}, 10, cid); !ok || len(d) != 1 {
		t.Fatal("non-duty txs must be ignored")
	}
}
