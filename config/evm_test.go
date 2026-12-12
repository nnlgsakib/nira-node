package config

import (
	"reflect"
	"testing"

	evmtypes "github.com/cosmos/evm/x/vm/types"
)

// A cosmos/evm update that moves its default fork schedule (a new fork turned on, a time
// changed) fails here: changing EVM rules is a scheduled decision, not a side effect of a bump.
// Decide when the new rules apply on each network (EVMChainConfig), then update this test.
func TestEVMChainConfigPinned(t *testing.T) {
	for _, id := range []uint64{0, MainnetEVMChainID, TestnetEVMChainID, DevnetEVMChainID} {
		if got, lib := EVMChainConfig(id), evmtypes.DefaultChainConfig(id); !reflect.DeepEqual(got, lib) {
			t.Fatalf("cosmos/evm default EVM rules differ from Nira's pinned schedule for %d:\nnira: %+v\nlib:  %+v", id, got, lib)
		}
		if err := EVMChainConfig(id).Validate(); err != nil {
			t.Fatal(err)
		}
	}
}
