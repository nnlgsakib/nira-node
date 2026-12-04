package config

import (
	"fmt"
	"regexp"
	"strconv"
)

// Nira Chain network identity (Q1). The Cosmos chain ID embeds the EVM chain ID
// ("nira_<evm id>-<revision>"), so the two can never disagree.
const (
	ChainName    = "Nira Chain"
	Symbol       = "NIRA"
	BaseDenom    = "anira" // 10^-18 NIRA
	DisplayDenom = "nira"
	Decimals     = 18

	MainnetEVMChainID uint64 = 9988990
	DevnetEVMChainID  uint64 = 9988991
	TestnetEVMChainID uint64 = 9988992

	MainnetChainID = "nira_9988990-1"
	DevnetChainID  = "nira_9988991-1"
	TestnetChainID = "nira_9988992-1"
)

var chainIDRe = regexp.MustCompile(`^nira_([1-9][0-9]*)-([1-9][0-9]*)$`)

// EVMChainIDFromChainID parses "nira_9988991-1" -> 9988991.
func EVMChainIDFromChainID(chainID string) (uint64, error) {
	m := chainIDRe.FindStringSubmatch(chainID)
	if m == nil {
		return 0, fmt.Errorf("chain id %q: want nira_<evm chain id>-<revision>", chainID)
	}
	return strconv.ParseUint(m[1], 10, 64)
}

// NetworkName returns "mainnet", "testnet", "devnet" or "custom" for an EVM chain ID.
func NetworkName(evmChainID uint64) string {
	switch evmChainID {
	case MainnetEVMChainID:
		return "mainnet"
	case TestnetEVMChainID:
		return "testnet"
	case DevnetEVMChainID:
		return "devnet"
	}
	return "custom"
}
