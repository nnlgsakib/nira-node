package sysvalset

import (
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm"
)

// Value calls are kept, zero-value and top-level frames are not, and a reverted frame drops
// everything inside it.
func TestTransfers(t *testing.T) {
	a, b, c := common.Address{1}, common.Address{2}, common.Address{3}
	var tr transfers
	call := byte(vm.CALL)
	tr.enter(0, call, a, b, nil, 100, big.NewInt(0)) // the system call itself
	tr.enter(1, call, b, c, nil, 10, big.NewInt(7))  // slash to reserve: kept
	tr.exit(1, nil, 0, nil, false)
	tr.enter(1, call, b, c, nil, 10, big.NewInt(0)) // no value: not a transfer
	tr.exit(1, nil, 0, nil, false)
	tr.enter(1, call, b, a, nil, 10, big.NewInt(5)) // reverted, with a nested transfer
	tr.enter(2, call, a, c, nil, 5, big.NewInt(1))
	tr.exit(2, nil, 0, nil, false)
	tr.exit(1, nil, 0, nil, true)
	tr.exit(0, nil, 0, nil, false)
	if len(tr.calls) != 1 || tr.calls[0].To != c || tr.calls[0].Value.ToInt().Int64() != 7 || tr.calls[0].Type != "CALL" {
		t.Fatalf("%+v", tr.calls)
	}
}
