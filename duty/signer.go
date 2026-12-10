package duty

import (
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"sync"

	"github.com/cometbft/cometbft/p2p"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
)

// Signer holds the duty key: in this process (LocalSigner) or in a separate signer process
// (RemoteSigner, Q17). Only SignAttestation can get a validator slashed (double attestation), so
// it is the call the guard protects; envelopes and randomness secrets cannot.
type Signer interface {
	Address() common.Address
	// SignEnvelope signs a duty envelope (duty.go digest); 65 bytes, v ∈ {0,1}.
	SignEnvelope(validUntil uint64, to common.Address, data []byte) ([]byte, error)
	// SignAttestation signs the FINALITY EIP-712 Attestation(height, blockHash); v ∈ {27,28}.
	// Refuses a second, different hash for a height it already signed.
	SignAttestation(height uint64, hash common.Hash) ([]byte, error)
	// Secret is the randomness secret for an epoch, derived from the key.
	Secret(epoch uint32) (common.Hash, error)
	// SignRecovery signs RecoveryDigest(haltHeight, stateHash); 65 bytes, v ∈ {0,1}. The signer
	// builds the digest itself, so it never signs an arbitrary hash for the node.
	SignRecovery(haltHeight int64, stateHash common.Hash) ([]byte, error)
}

// AttestationDigest is FINALITY.digest(height, hash): EIP-712 with domain
// {name "ChainCheckpoint", version "1", chainId}.
func AttestationDigest(chainID *big.Int, height uint64, hash common.Hash) common.Hash {
	domain := crypto.Keccak256(
		crypto.Keccak256([]byte("EIP712Domain(string name,string version,uint256 chainId)")),
		crypto.Keccak256([]byte("ChainCheckpoint")), crypto.Keccak256([]byte("1")), common.BigToHash(chainID).Bytes())
	st := crypto.Keccak256(crypto.Keccak256([]byte("Attestation(uint64 height,bytes32 blockHash)")),
		common.BigToHash(new(big.Int).SetUint64(height)).Bytes(), hash.Bytes())
	return crypto.Keccak256Hash([]byte("\x19\x01"), domain, st)
}

// LocalSigner signs with a key in this process; Guard (if set) persists what it attested.
type LocalSigner struct {
	Key     *ecdsa.PrivateKey
	ChainID *big.Int
	Guard   *Guard
}

func (s *LocalSigner) Address() common.Address { return crypto.PubkeyToAddress(s.Key.PublicKey) }

func (s *LocalSigner) SignEnvelope(validUntil uint64, to common.Address, data []byte) ([]byte, error) {
	return crypto.Sign(digest(s.ChainID, validUntil, to, data), s.Key)
}

func (s *LocalSigner) SignAttestation(height uint64, hash common.Hash) ([]byte, error) {
	if s.Guard != nil {
		if err := s.Guard.Check(height, hash); err != nil {
			return nil, err
		}
	}
	d := AttestationDigest(s.ChainID, height, hash)
	sig, err := crypto.Sign(d[:], s.Key)
	if err != nil {
		return nil, err
	}
	sig[64] += 27
	return sig, nil
}

func (s *LocalSigner) SignRecovery(haltHeight int64, stateHash common.Hash) ([]byte, error) {
	return crypto.Sign(RecoveryDigest(s.ChainID, haltHeight, stateHash).Bytes(), s.Key)
}

func (s *LocalSigner) Secret(e uint32) (common.Hash, error) {
	return crypto.Keccak256Hash(crypto.FromECDSA(s.Key), []byte("nira-rand"), common.BigToHash(s.ChainID).Bytes(), be32(e)), nil
}

// Guard is slashing protection for attestations, like an Ethereum validator client's: it records
// the hash signed for each checkpoint height and refuses a different one. The record is written
// to disk before the signature is released, so a crash cannot lose it. It keeps the last
// guardKeep heights and refuses anything older than the oldest kept one.
//
// One guard protects one signer. Two nodes with copies of the same duty key each have their own
// guard and can still double-attest: run one signer (RemoteSigner) for both instead.
type Guard struct {
	path string
	mu   sync.Mutex
	m    map[uint64]common.Hash
}

const guardKeep = 128

var ErrConflict = errors.New("duty guard: refusing to sign a second hash for this checkpoint height")

func GuardFile(home string) string { return filepath.Join(home, "data", "duty_sign_state.json") }

func LoadGuard(path string) (*Guard, error) {
	g := &Guard{path: path, m: map[uint64]common.Hash{}}
	bz, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return g, nil
	}
	if err != nil {
		return nil, err
	}
	var f map[string]common.Hash
	if err := json.Unmarshal(bz, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for k, v := range f {
		h, err := strconv.ParseUint(k, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		g.m[h] = v
	}
	return g, nil
}

// Check allows signing hash at height (and records it), or returns ErrConflict.
func (g *Guard) Check(height uint64, hash common.Hash) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if prev, ok := g.m[height]; ok {
		if prev != hash {
			return fmt.Errorf("%w: height %d signed %s, asked %s", ErrConflict, height, prev.Hex(), hash.Hex())
		}
		return nil // same message again: harmless
	}
	hs := make([]uint64, 0, len(g.m))
	for h := range g.m {
		hs = append(hs, h)
	}
	sort.Slice(hs, func(i, j int) bool { return hs[i] < hs[j] })
	if len(hs) >= guardKeep && height < hs[0] {
		return fmt.Errorf("%w: height %d is older than the protected window", ErrConflict, height)
	}
	g.m[height] = hash
	for len(hs) >= guardKeep { // drop the oldest
		delete(g.m, hs[0])
		hs = hs[1:]
	}
	return g.save()
}

func (g *Guard) save() error {
	f := make(map[string]common.Hash, len(g.m))
	for h, v := range g.m {
		f[strconv.FormatUint(h, 10)] = v
	}
	bz, err := json.Marshal(f)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(g.path), 0o700); err != nil {
		return err
	}
	tmp := g.path + ".tmp"
	fh, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := fh.Write(bz); err != nil {
		fh.Close()
		return err
	}
	if err := fh.Sync(); err != nil { // durable before the signature leaves
		fh.Close()
		return err
	}
	if err := fh.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, g.path)
}

// NewSigner returns the node's duty signer: the remote signer at addr (pinned to p2p ID id,
// authenticated with this node's node_key.json) or, when addr is empty, the local key
// config/duty_key.json with its guard data/duty_sign_state.json.
func NewSigner(home, addr, id string, chainID *big.Int) (Signer, error) {
	if addr != "" {
		nk, err := p2p.LoadNodeKey(filepath.Join(home, "config", "node_key.json"))
		if err != nil {
			return nil, err
		}
		return NewRemoteSigner(addr, p2p.ID(id), nk.PrivKey)
	}
	k, err := LoadOrCreateKey(KeyFile(home))
	if err != nil {
		return nil, err
	}
	g, err := LoadGuard(GuardFile(home))
	if err != nil {
		return nil, err
	}
	return &LocalSigner{Key: k, ChainID: chainID, Guard: g}, nil
}

// DutyDigest is STAKING.dutyDigest(operator): keccak256("nira-duty-key-v1" ‖ chainId (32) ‖ operator).
// A duty key signs it to agree to serve that operator's validator (register, setDuty).
func DutyDigest(chainID *big.Int, operator common.Address) []byte {
	return crypto.Keccak256([]byte("nira-duty-key-v1"), common.BigToHash(chainID).Bytes(), operator.Bytes())
}

// DutyPoP signs DutyDigest: 65 bytes, v ∈ {27,28} as the contract's ECDSA.recover expects.
func DutyPoP(key *ecdsa.PrivateKey, chainID *big.Int, operator common.Address) ([]byte, error) {
	sig, err := crypto.Sign(DutyDigest(chainID, operator), key)
	if err != nil {
		return nil, err
	}
	sig[64] += 27
	return sig, nil
}

// dutyOfPoP is the duty address that made a DutyPoP for operator.
func dutyOfPoP(sig []byte, chainID *big.Int, operator common.Address) (common.Address, error) {
	if len(sig) != 65 || (sig[64] != 27 && sig[64] != 28) {
		return common.Address{}, fmt.Errorf("bad signature")
	}
	s := append([]byte{}, sig...)
	s[64] -= 27
	pub, err := crypto.SigToPub(DutyDigest(chainID, operator), s)
	if err != nil {
		return common.Address{}, err
	}
	return crypto.PubkeyToAddress(*pub), nil
}
