// Package sysabi holds the ABIs and fixed addresses of Nira's system contracts
// (contracts/src). Regenerate the JSON with scripts/gen_abi.py after `forge build`.
package sysabi

import (
	"bytes"
	"embed"
	"math/big"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

//go:embed *.json
var files embed.FS

var (
	SystemCaller = common.HexToAddress("0xfffffffffffffffffffffffffffffffffffffffe")
	Staking      = common.HexToAddress("0x0000000000000000000000000000000000001000")
	Committee    = common.HexToAddress("0x0000000000000000000000000000000000001001")
	Random       = common.HexToAddress("0x0000000000000000000000000000000000001002")
	Finality     = common.HexToAddress("0x0000000000000000000000000000000000001003")
	Reserve      = common.HexToAddress("0x0000000000000000000000000000000000001004")

	StakingABI   = load("SystemStaking")
	CommitteeABI = load("SystemCommittee")
	RandomABI    = load("SystemRandom")
	FinalityABI  = load("SystemFinality")
	ReserveABI   = load("SystemReserve")

	// ByAddress maps each system contract to its name and ABI (event decoding).
	ByAddress = map[common.Address]Contract{
		Staking:   {"staking", StakingABI},
		Committee: {"committee", CommitteeABI},
		Random:    {"random", RandomABI},
		Finality:  {"finality", FinalityABI},
		Reserve:   {"reserve", ReserveABI},
	}
)

type Contract struct {
	Name string
	ABI  abi.ABI
}

func load(name string) abi.ABI {
	bz, err := files.ReadFile(name + ".json")
	if err != nil {
		panic(err)
	}
	a, err := abi.JSON(bytes.NewReader(bz))
	if err != nil {
		panic(err)
	}
	return a
}

// Validator mirrors `struct Validator` in System.sol (field names match the ABI tuple).
type Validator struct {
	Operator           common.Address
	Status             uint8
	Seated             bool
	Tombstoned         bool
	ActivationEpoch    uint32
	ConsPubKey         [32]byte
	Bond               *big.Int
	ActiveSince        uint64
	JailedUntilEpoch   uint32
	RotationEpochPlus1 uint32
	ReadyEpoch         uint32
	UnbondEndHeight    uint64
	SignEpoch          uint32
	SignCount          uint32
	LastSigned         uint64
	Duty               common.Address
}

// StatusNames index = Status enum in System.sol.
var StatusNames = []string{"none", "pending", "active", "jailed", "exiting", "unbonding", "withdrawn", "tombstoned"}

func StatusName(s uint8) string {
	if int(s) < len(StatusNames) {
		return StatusNames[s]
	}
	return "unknown"
}

// EventSystemTx is the ABCI event (FinalizeBlock events, not part of the app hash) that records a
// consensus-level EVM call: a bridge system call that emitted events, or a validator duty. The
// JSON-RPC server shows each one as a system transaction (explorer/systx.go).
const EventSystemTx = "nira_system_tx"

// SystemTx is the event's "tx" attribute (JSON).
type SystemTx struct {
	From    common.Address `json:"from"`
	To      common.Address `json:"to"`
	Input   hexutil.Bytes  `json:"input"`
	GasUsed hexutil.Uint64 `json:"gasUsed"`
	Logs    []SystemLog    `json:"logs"`
	Calls   []SystemCall   `json:"calls,omitempty"` // inner calls that moved value (not reverted)
}

// SystemCall: one value-moving inner call of a system transaction (callTracer frame fields).
type SystemCall struct {
	Type  string         `json:"type"`
	From  common.Address `json:"from"`
	To    common.Address `json:"to"`
	Value *hexutil.Big   `json:"value"`
	Gas   hexutil.Uint64 `json:"gas"`
}

type SystemLog struct {
	Address common.Address `json:"address"`
	Topics  []common.Hash  `json:"topics"`
	Data    hexutil.Bytes  `json:"data"`
}
