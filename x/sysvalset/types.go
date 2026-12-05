// Package sysvalset is the consensus bridge (docs/spec/bridge.md, ADR-0010).
// It is the only native validator logic: it feeds consensus facts into the EVM
// system contracts and turns the committee they return into CometBFT validator updates.
// It never decides who validates.
package sysvalset

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

const ModuleName = "sysvalset"

// Params mirror P-BRIDGE-*, P-COMM-* parameters. Changed only by chain upgrade (ADR-0005).
type Params struct {
	SystemCaller      string `json:"system_caller"`      // hex address with no private key (INV-BRIDGE-3)
	CommitteeContract string `json:"committee_contract"` // hex; OnEpochEnd target
	SignersContract   string `json:"signers_contract"`   // hex; RecordSigners target (STAKING)
	ReserveContract   string `json:"reserve_contract"`   // hex; fee sweep target (RESERVE)
	FinalityContract  string `json:"finality_contract"`  // hex; OpenCheckpoint target (FINALITY)
	FinInterval       int64  `json:"fin_interval"`       // P-FIN-interval; must equal the contract constant
	EpochLength       int64  `json:"epoch_length"`       // P-COMM-epoch_length (blocks)
	BlockGas          uint64 `json:"block_gas"`          // P-BRIDGE-block_gas
	EpochGas          uint64 `json:"epoch_gas"`          // P-BRIDGE-epoch_gas
	MaxSize           int    `json:"max_size"`           // P-COMM-size
	MaxChange         int    `json:"max_change"`         // P-COMM-max_change
}

func DefaultParams() Params {
	return Params{
		SystemCaller: "0xfffffffffffffffffffffffffffffffffffffffe",
		EpochLength:  1800,
		FinInterval:  300,
		BlockGas:     3_000_000,
		EpochGas:     30_000_000,
		MaxSize:      100,
		MaxChange:    33,
	}
}

func (p Params) Validate() error {
	if !common.IsHexAddress(p.SystemCaller) {
		return fmt.Errorf("system_caller: not a hex address")
	}
	for name, a := range map[string]string{"committee_contract": p.CommitteeContract, "signers_contract": p.SignersContract, "reserve_contract": p.ReserveContract, "finality_contract": p.FinalityContract} {
		if a != "" && !common.IsHexAddress(a) {
			return fmt.Errorf("%s: not a hex address", name)
		}
	}
	if p.EpochLength < 1 || p.FinInterval < 1 || p.BlockGas == 0 || p.EpochGas == 0 {
		return fmt.Errorf("epoch_length, fin_interval, block_gas, epoch_gas must be > 0")
	}
	if p.MaxSize < 1 || p.MaxChange < 1 || p.MaxChange > p.MaxSize {
		return fmt.Errorf("need 1 <= max_change <= max_size")
	}
	return nil
}

// Member is one consensus validator. Power is always 1 (ADR-0004, INV-CONS-2).
type Member struct {
	PubKey   []byte `json:"pub_key"`        // ed25519, 32 bytes
	Operator string `json:"operator"`       // hex EVM address; block coinbase
	Duty     string `json:"duty,omitempty"` // genesis only: the node's duty address (ADR-0013)
}

// ConsAddr is CometBFT's validator address: first 20 bytes of sha256(pubkey).
func ConsAddr(pk []byte) []byte {
	h := sha256.Sum256(pk)
	return h[:20]
}

type GenesisState struct {
	Params     Params    `json:"params"`
	Validators []Member  `json:"validators"`
	Recovery   *Recovery `json:"recovery,omitempty"` // halt recovery restart (docs/spec/finality.md §5)
}

// Recovery marks a restart from exported state after a halt at HaltHeight. Signatures are
// duty-key signatures (65 bytes, hex) over RecoveryDigest; InitGenesis requires more than 2/3
// of the Active pool and redraws the committee from the signers (COMMITTEE.recover).
type Recovery struct {
	HaltHeight int64 `json:"halt_height"`
	// Time and CometBFT hash of the committed block at HaltHeight, read from the node's block store.
	// Signed with the rest of app_state: genesis_time must be HaltTime + 1 s (time never goes back),
	// and JSON-RPC links the first recovered block to HaltBlockHash.
	HaltTime      time.Time     `json:"halt_time"`
	HaltBlockHash hexutil.Bytes `json:"halt_block_hash"`
	Signatures    []string      `json:"signatures"`
}

// RecoveryGenesisTime is the genesis_time of a recovery genesis: one second after the halt block.
func (r Recovery) GenesisTime() time.Time { return r.HaltTime.Add(time.Second).UTC() }

func DefaultGenesis() *GenesisState {
	return &GenesisState{Params: DefaultParams()}
}

func (gs GenesisState) Validate() error {
	if err := gs.Params.Validate(); err != nil {
		return err
	}
	if r := gs.Recovery; r != nil && (r.HaltTime.IsZero() || len(r.HaltBlockHash) != 32) {
		return fmt.Errorf("recovery: halt_time and a 32-byte halt_block_hash are required")
	}
	keys := make([][]byte, len(gs.Validators))
	for i, v := range gs.Validators {
		if !common.IsHexAddress(v.Operator) {
			return fmt.Errorf("validator %d: bad operator", i)
		}
		if v.Duty != "" && !common.IsHexAddress(v.Duty) {
			return fmt.Errorf("validator %d: bad duty address", i)
		}
		keys[i] = v.PubKey
	}
	// Genesis may start empty only in DefaultGenesis (CLI init); a real chain needs >= 1.
	if len(keys) == 0 {
		return nil
	}
	return ValidateSet(keys, nil, gs.Params.MaxSize, gs.Params.MaxSize)
}

// ValidateSet implements BRIDGE checks V1–V4 (INV-BRIDGE-1). prev == nil skips V4.
func ValidateSet(keys, prev [][]byte, maxSize, maxChange int) error {
	if len(keys) < 1 || len(keys) > maxSize { // V1
		return fmt.Errorf("V1: set size %d not in [1, %d]", len(keys), maxSize)
	}
	seen := make(map[string]bool, len(keys))
	for i, k := range keys {
		if len(k) != ed25519.PublicKeySize { // V2 (length; point validity checked by CometBFT on update, PoP in STAKE)
			return fmt.Errorf("V2: key %d has %d bytes", i, len(k))
		}
		if seen[string(k)] { // V3
			return fmt.Errorf("V3: duplicate key %x", k)
		}
		seen[string(k)] = true
	}
	if prev == nil {
		return nil
	}
	prevSet := make(map[string]bool, len(prev))
	for _, k := range prev {
		prevSet[string(k)] = true
	}
	added, removed := 0, 0
	for k := range seen {
		if !prevSet[k] {
			added++
		}
	}
	for k := range prevSet {
		if !seen[k] {
			removed++
		}
	}
	if added > maxChange || removed > maxChange { // V4
		return fmt.Errorf("V4: change +%d/-%d exceeds %d", added, removed, maxChange)
	}
	return nil
}

func mustJSON(v any) []byte {
	bz, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return bz
}
