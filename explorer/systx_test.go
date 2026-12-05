package explorer

import (
	"math/big"
	"os"
	"path/filepath"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/eth/filters"

	"github.com/cosmos/cosmos-sdk/types/bech32"
	rpctypes "github.com/cosmos/evm/rpc/types"

	"nira/x/sysvalset"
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

func TestRecoveryGap(t *testing.T) {
	parent := common.HexToHash("0xc49a")
	g := newGap(sysvalset.Recovered{FirstHeight: 134, Parent: parent.Bytes()})
	if g.height != 133 || g.parent != parent || g.hash == (common.Hash{}) {
		t.Fatalf("%+v", g)
	}
	if g2 := newGap(sysvalset.Recovered{FirstHeight: 135, Parent: parent.Bytes()}); g2.hash == g.hash {
		t.Fatal("gap hash must depend on the height")
	}
	n, other := rpctypes.BlockNumber(133), rpctypes.BlockNumber(134)
	if !g.is(n) || g.is(other) || !g.isHash(g.hash) || g.isHash(parent) {
		t.Fatal("is/isHash")
	}
	if !g.at(rpctypes.BlockNumberOrHash{BlockNumber: &n}) || !g.at(rpctypes.BlockNumberOrHash{BlockHash: &g.hash}) || g.at(rpctypes.BlockNumberOrHash{BlockNumber: &other}) {
		t.Fatal("at")
	}
	none := &gap{height: -1}
	if none.is(rpctypes.BlockNumber(-1)) || none.isHash(common.Hash{}) {
		t.Fatal("no recovery: no gap")
	}
}

func TestGenesisBalances(t *testing.T) {
	addr := common.HexToAddress("0x8bb3c4d184243cb6466a4d647ecbd04f2608c91d")
	b32, _ := bech32.ConvertAndEncode("nira", addr.Bytes())
	path := filepath.Join(t.TempDir(), "genesis.json")
	g := `{"app_state":{"evm":{"params":{"evm_denom":"anira"}},"bank":{"balances":[{"address":"` + b32 +
		`","coins":[{"denom":"other","amount":"5"},{"denom":"anira","amount":"1100000000000000000000000"}]}]}}}`
	if err := os.WriteFile(path, []byte(g), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := genesisBalances(path)
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := new(big.Int).SetString("1100000000000000000000000", 10); len(m) != 1 || m[addr].Cmp(want) != 0 {
		t.Fatalf("%v", m)
	}
}
