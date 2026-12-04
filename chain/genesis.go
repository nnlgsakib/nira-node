package nira

import (
	"encoding/json"
	ed25519pc "nira/precompiles/ed25519"

	feemarkettypes "github.com/cosmos/evm/x/feemarket/types"
	evmtypes "github.com/cosmos/evm/x/vm/types"
)

// GenesisState of the blockchain: raw JSON per module.
type GenesisState map[string]json.RawMessage

// NewEVMGenesisState: no static precompiles (staking/distribution/gov/ics/erc20 are not
// wired, ADR-0010); standard preinstalls (Create2, Multicall3, Permit2, Safe factory) kept.
func NewEVMGenesisState() *evmtypes.GenesisState {
	gs := evmtypes.DefaultGenesisState()
	gs.Params.ActiveStaticPrecompiles = []string{ed25519pc.Address.Hex()} // only Nira's; Cosmos precompiles off (ADR-0010)
	gs.Preinstalls = evmtypes.DefaultPreinstalls
	return gs
}

// NewFeeMarketGenesisState: EIP-1559 base fee on (fees go to RESERVE, not burned).
func NewFeeMarketGenesisState() *feemarkettypes.GenesisState {
	return feemarkettypes.DefaultGenesisState()
}
