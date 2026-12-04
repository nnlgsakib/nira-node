// Package duty carries validator duties (attest, commit, reveal, unjail after downtime) as
// zero-fee system transactions (ADR-0013).
//
// The node signs each duty with its duty key and gossips it through CometBFT's mempool next to
// normal transactions. Duty transactions skip the EVM tx pool and the fee market. The proposer
// puts them first in the block. Every node verifies them in ProcessProposal (stateless) and runs
// them in BeginBlock as an EVM call from the duty address, with no fee and no nonce. Only
// allowlisted (contract, function) pairs can be called this way. The contracts enforce the duty
// rules: one attestation per checkpoint, one commit and one reveal per epoch, unjail only when due.
//
// Wire format: Magic(8) | validUntil(8, big endian) | to(20) | sig(65, v in {0,1}) | calldata.
// The first byte is 0x00, which can never start a Cosmos TxRaw (protobuf field tag 0 is invalid).
package duty

import (
	"bytes"
	"crypto/ecdsa"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"

	"nira/sysabi"
)

const (
	MaxPerBlock = 256 // duties per block (execution bound: MaxPerBlock * Gas)
	// MaxPerSigner bounds one duty key per block. An honest node has at most attest (two
	// checkpoints overlapping), commit, reveal and unjail due at once.
	MaxPerSigner = 8
	Gas          = 500_000 // gas cap per duty call; attest uses ~110k
	TTL          = 30      // validUntil may be at most this many blocks ahead
	maxData      = 512     // attest calldata is 324 bytes
	headerLen    = 8 + 8 + 20 + 65
)

var Magic = []byte{0x00, 'N', 'I', 'R', 'A', 'D', 'T', '1'}

// allowed lists every function a duty tx may call. None of them is privileged for
// SYSTEM_CALLER; the call runs from the signer's own (duty) address.
var allowed = map[common.Address][][4]byte{
	sysabi.Finality: {sel(sysabi.FinalityABI.Methods["attest"].ID)},
	sysabi.Random:   {sel(sysabi.RandomABI.Methods["commit"].ID), sel(sysabi.RandomABI.Methods["reveal"].ID)},
	sysabi.Staking:  {sel(sysabi.StakingABI.Methods["unjailByDuty"].ID)},
}

func sel(id []byte) (s [4]byte) { copy(s[:], id); return }

type Duty struct {
	ValidUntil uint64
	To         common.Address
	Data       []byte
	Signer     common.Address
}

// Key identifies a duty independent of its expiry: the same action re-signed later dedups.
func (d *Duty) Key() common.Hash {
	return crypto.Keccak256Hash(d.Signer.Bytes(), d.To.Bytes(), d.Data)
}

func Is(bz []byte) bool { return bytes.HasPrefix(bz, Magic) }

func digest(chainID *big.Int, validUntil uint64, to common.Address, data []byte) []byte {
	return crypto.Keccak256([]byte("nira-duty-v1"), common.BigToHash(chainID).Bytes(), be64(validUntil), to.Bytes(), data)
}

func Sign(key *ecdsa.PrivateKey, chainID *big.Int, validUntil uint64, to common.Address, data []byte) ([]byte, error) {
	sig, err := crypto.Sign(digest(chainID, validUntil, to, data), key)
	if err != nil {
		return nil, err
	}
	return envelope(sig, validUntil, to, data), nil
}

func envelope(sig []byte, validUntil uint64, to common.Address, data []byte) []byte {
	return append(append(append(append(append([]byte{}, Magic...), be64(validUntil)...), to.Bytes()...), sig...), data...)
}

// Parse checks everything that needs no state: format, allowlist, signature (low-s only).
func Parse(bz []byte, chainID *big.Int) (*Duty, error) {
	if !Is(bz) || len(bz) < headerLen+4 || len(bz) > headerLen+maxData {
		return nil, errors.New("duty: bad length")
	}
	d := &Duty{ValidUntil: binary.BigEndian.Uint64(bz[8:16]), To: common.BytesToAddress(bz[16:36]), Data: bz[headerLen:]}
	sig := bz[36:headerLen]
	ok := false
	for _, s := range allowed[d.To] {
		ok = ok || bytes.Equal(s[:], d.Data[:4])
	}
	if !ok {
		return nil, fmt.Errorf("duty: call not allowed")
	}
	if !crypto.ValidateSignatureValues(sig[64], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:64]), true) {
		return nil, errors.New("duty: bad signature values")
	}
	pub, err := crypto.SigToPub(digest(chainID, d.ValidUntil, d.To, d.Data), sig)
	if err != nil {
		return nil, fmt.Errorf("duty: %w", err)
	}
	d.Signer = crypto.PubkeyToAddress(*pub)
	return d, nil
}

// Live: may run at height h (not expired, not too far ahead).
func (d *Duty) Live(h int64) bool { return Live(d.ValidUntil, h) }

// Live: a duty with this validUntil may be included at height h.
func Live(validUntil uint64, h int64) bool {
	return h > 0 && validUntil >= uint64(h) && validUntil <= uint64(h)+TTL
}

// ForBlock returns the duties a block at height h runs, in block order: valid, live, distinct,
// at most MaxPerBlock. Deterministic: every node, including ones replaying blocks, gets the
// same list. ok=false means the block breaks the duty rules (ProcessProposal rejects it).
func ForBlock(txs [][]byte, h int64, chainID *big.Int) (out []*Duty, ok bool) {
	seen := map[common.Hash]bool{}
	per := map[common.Address]int{}
	ok = true
	for _, bz := range txs {
		if !Is(bz) {
			continue
		}
		d, err := Parse(bz, chainID)
		if err != nil || !d.Live(h) || seen[d.Key()] || len(out) == MaxPerBlock || per[d.Signer] == MaxPerSigner {
			ok = false
			continue
		}
		seen[d.Key()] = true
		per[d.Signer]++
		out = append(out, d)
	}
	return out, ok
}

func be64(x uint64) []byte { return binary.BigEndian.AppendUint64(nil, x) }
