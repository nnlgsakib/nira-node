package explorer

import (
	"testing"

	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/eth/filters"
)

func TestSysTxHash(t *testing.T) {
	h := SysTxHash(1_234_567, 3)
	if n, i, ok := parseSysTxHash(h); !ok || n != 1_234_567 || i != 3 {
		t.Fatalf("round trip: %d %d %v", n, i, ok)
	}
	if _, _, ok := parseSysTxHash(crypto.Keccak256Hash([]byte("evm tx"))); ok {
		t.Fatal("a keccak hash parsed as a system tx")
	}
	h[31] = 1 // tail must be zero
	if _, _, ok := parseSysTxHash(h); ok {
		t.Fatal("non-zero tail accepted")
	}
}

func TestMatchLog(t *testing.T) {
	a, b := common.HexToAddress("0x1001"), common.HexToAddress("0x1002")
	t0, t1 := common.HexToHash("0xaa"), common.HexToHash("0xbb")
	l := &ethtypes.Log{Address: a, Topics: []common.Hash{t0, t1}}
	for _, c := range []struct {
		crit filters.FilterCriteria
		want bool
	}{
		{filters.FilterCriteria{}, true},
		{filters.FilterCriteria{Addresses: []common.Address{b}}, false},
		{filters.FilterCriteria{Addresses: []common.Address{b, a}}, true},
		{filters.FilterCriteria{Topics: [][]common.Hash{{t0}}}, true},
		{filters.FilterCriteria{Topics: [][]common.Hash{nil, {t0, t1}}}, true},
		{filters.FilterCriteria{Topics: [][]common.Hash{{t1}}}, false},
		{filters.FilterCriteria{Topics: [][]common.Hash{nil, nil, {t0}}}, false}, // more positions than topics
	} {
		if got := matchLog(l, c.crit); got != c.want {
			t.Errorf("%+v: got %v", c.crit, got)
		}
	}
}
