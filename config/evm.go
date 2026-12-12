package config

import (
	sdkmath "cosmossdk.io/math"

	evmtypes "github.com/cosmos/evm/x/vm/types"
)

// EVMChainConfig is Nira's EVM fork schedule: which Ethereum rules apply. It is pinned here,
// not taken from cosmos/evm's defaults, so a library update cannot change EVM rules by itself
// (TestEVMChainConfigPinned fails when the library defaults move: decide, then update both).
//
// Pre-merge forks are by block number, later ones by block time (Unix seconds), as on Ethereum.
// To adopt a future fork: set its field to an announced time per network (switch on evmChainID),
// release the binary before that time; nodes without it stop with a wrong app hash after it.
// Osaka is on from genesis: every Nira network has run it since v0.3.0.
func EVMChainConfig(evmChainID uint64) *evmtypes.ChainConfig {
	if evmChainID == 0 { // CLI helpers build a throwaway app without a chain ID
		evmChainID = evmtypes.DefaultEVMChainID
	}
	zero := func() *sdkmath.Int { z := sdkmath.ZeroInt(); return &z }
	return &evmtypes.ChainConfig{
		ChainId:             evmChainID,
		Denom:               evmtypes.DefaultEVMDenom,
		Decimals:            evmtypes.DefaultEVMDecimals,
		HomesteadBlock:      zero(),
		DAOForkBlock:        zero(),
		DAOForkSupport:      true,
		EIP150Block:         zero(),
		EIP155Block:         zero(),
		EIP158Block:         zero(),
		ByzantiumBlock:      zero(),
		ConstantinopleBlock: zero(),
		PetersburgBlock:     zero(),
		IstanbulBlock:       zero(),
		MuirGlacierBlock:    zero(),
		BerlinBlock:         zero(),
		LondonBlock:         zero(),
		ArrowGlacierBlock:   zero(),
		GrayGlacierBlock:    zero(),
		MergeNetsplitBlock:  zero(),
		ShanghaiTime:        zero(),
		CancunTime:          zero(),
		PragueTime:          zero(),
		OsakaTime:           zero(),
		VerkleTime:          nil, // not scheduled
	}
}

// SetEVMChainConfig replaces the default chain config x/vm's keeper installed (a process-wide
// global that cosmos/evm only lets the keeper set once). Call right after evmkeeper.NewKeeper.
func SetEVMChainConfig(evmChainID uint64) error {
	evmtypes.GetChainConfig().ChainId = evmtypes.DefaultEVMChainID // unlocks the one-time setter
	return evmtypes.SetChainConfig(EVMChainConfig(evmChainID))
}
