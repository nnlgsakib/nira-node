package duty

import (
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"

	"nira/sysabi"
)

func TestDutyFormat(t *testing.T) {
	k, _ := crypto.GenerateKey()
	cid := big.NewInt(9988991)
	data, _ := sysabi.StakingABI.Pack("unjailByDuty")
	bz, err := Sign(k, cid, 100, sysabi.Staking, data)
	if err != nil {
		t.Fatal(err)
	}
	d, err := Parse(bz, cid)
	if err != nil || d.Signer != crypto.PubkeyToAddress(k.PublicKey) || d.ValidUntil != 100 {
		t.Fatalf("parse: %v %+v", err, d)
	}
	if !d.Live(100) || !d.Live(70) || d.Live(101) || d.Live(69) {
		t.Fatal("liveness window")
	}
	// other network: signature recovers a different signer
	if d2, err := Parse(bz, big.NewInt(9988990)); err == nil && d2.Signer == d.Signer {
		t.Fatal("cross-chain replay")
	}
	// privileged or unknown calls are never allowed
	for _, c := range []struct {
		to   common.Address
		data []byte
	}{
		{sysabi.Staking, must(sysabi.StakingABI.Pack("recordSigners", uint64(1), []common.Address{}, []common.Address{}))},
		{sysabi.Committee, must(sysabi.CommitteeABI.Pack("currentEpoch"))},
		{sysabi.Staking, must(sysabi.StakingABI.Pack("unjail"))},
	} {
		bad, _ := Sign(k, cid, 100, c.to, c.data)
		if _, err := Parse(bad, cid); err == nil {
			t.Fatal("disallowed call parsed")
		}
	}
	// tampering breaks the signature binding
	bz2 := append([]byte{}, bz...)
	bz2[15]++ // validUntil
	if d2, err := Parse(bz2, cid); err == nil && d2.Signer == d.Signer {
		t.Fatal("tampered expiry accepted")
	}
	// block rules: duplicates and expired duties make the block invalid
	if got, ok := ForBlock([][]byte{bz, []byte("evm tx")}, 90, cid); !ok || len(got) != 1 {
		t.Fatal("valid block rejected")
	}
	if _, ok := ForBlock([][]byte{bz, bz}, 90, cid); ok {
		t.Fatal("duplicate accepted")
	}
	if _, ok := ForBlock([][]byte{bz}, 101, cid); ok {
		t.Fatal("expired accepted")
	}
}

func TestPool(t *testing.T) {
	k, _ := crypto.GenerateKey()
	cid := big.NewInt(1)
	h := int64(10)
	p := &Pool{ChainID: cid, Height: func() int64 { return h }, Check: func(*Duty) error { return nil }}
	data, _ := sysabi.StakingABI.Pack("unjailByDuty")
	bz, _ := Sign(k, cid, 20, sysabi.Staking, data)
	if err := p.Add(bz); err != nil {
		t.Fatal(err)
	}
	if err := p.Add(bz); err != ErrKnown {
		t.Fatal("dedup")
	}
	if r := p.Reap(); len(r) != 1 || len(p.Reap()) != 0 {
		t.Fatal("reap once")
	}
	if s, _ := p.Select(11, 1<<20); len(s) != 1 {
		t.Fatal("select")
	}
	p.Update(20, nil) // expired after 20
	if s, _ := p.Select(21, 1<<20); len(s) != 0 {
		t.Fatal("expired kept")
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}
