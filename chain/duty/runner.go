package duty

import (
	"crypto/ecdsa"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"cosmossdk.io/log/v2"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"

	"nira/sysabi"
)

var Bond = new(big.Int).Mul(big.NewInt(100_000), big.NewInt(1e18))

// KeyFile is the node's duty key, next to priv_validator_key.json. It holds no funds.
func KeyFile(home string) string { return filepath.Join(home, "config", "duty_key.json") }

type keyJSON struct {
	Address string `json:"address"`
	PrivKey string `json:"priv_key"`
}

// LoadOrCreateKey reads the duty key, creating it (mode 0600) on first use, like node_key.json.
func LoadOrCreateKey(path string) (*ecdsa.PrivateKey, error) {
	bz, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		k, err := crypto.GenerateKey()
		if err != nil {
			return nil, err
		}
		out, _ := json.MarshalIndent(keyJSON{crypto.PubkeyToAddress(k.PublicKey).Hex(), common.Bytes2Hex(crypto.FromECDSA(k))}, "", "  ")
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, out, 0o600); err != nil {
			return nil, err
		}
		return k, nil
	}
	if err != nil {
		return nil, err
	}
	var f keyJSON
	if err := json.Unmarshal(bz, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return crypto.HexToECDSA(strings.TrimPrefix(f.PrivKey, "0x"))
}

// Runner performs this node's duties after every committed block, inside the node process.
type Runner struct {
	KeyPath     string // loaded (or created) at the first commit, so CLI commands never touch it
	Key         *ecdsa.PrivateKey
	ChainID     *big.Int
	Pool        *Pool
	Log         log.Logger
	FinInterval func() uint64
	// View calls a system contract view on the latest committed state.
	View func(to common.Address, a abi.ABI, method string, args ...any) ([]any, error)

	once   sync.Once
	wake   chan struct{}
	me     common.Address
	warned map[string]bool
}

// Notify is called after each commit; never blocks consensus.
func (r *Runner) Notify() {
	r.once.Do(func() {
		if r.Key == nil {
			k, err := LoadOrCreateKey(r.KeyPath)
			if err != nil {
				r.Log.Error("validator duties disabled: duty key", "path", r.KeyPath, "err", err)
				return
			}
			r.Key = k
		}
		r.wake = make(chan struct{}, 1)
		r.me = crypto.PubkeyToAddress(r.Key.PublicKey)
		r.warned = map[string]bool{}
		r.Log.Info("validator duties enabled", "duty_address", r.me)
		go r.loop()
	})
	if r.wake == nil {
		return
	}
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func (r *Runner) loop() {
	for range r.wake {
		func() {
			defer func() {
				if p := recover(); p != nil {
					r.Log.Error("duty runner panic", "err", p)
				}
			}()
			if err := r.tick(); err != nil {
				r.Log.Debug("duty check failed", "err", err)
			}
		}()
	}
}

func (r *Runner) tick() error {
	h := r.Pool.Height()
	out, err := r.View(sysabi.Staking, sysabi.StakingABI, "idOfDuty", r.me)
	if err != nil {
		return err
	}
	id := out[0].(uint64)
	if id == 0 {
		r.once1("unregistered", "duty key not bound to a validator; register with `nirad duty register-tx`", "duty_address", r.me)
		return nil
	}
	if out, err = r.View(sysabi.Staking, sysabi.StakingABI, "getValidator", id); err != nil {
		return err
	}
	var v sysabi.Validator
	abi.ConvertType(out[0], &v) // panics on mismatch; loop recovers
	if out, err = r.View(sysabi.Committee, sysabi.CommitteeABI, "currentEpoch"); err != nil {
		return err
	}
	e := out[0].(uint32)
	status := sysabi.StatusName(v.Status)

	if v.Seated { // randomness: commit for e+1, reveal for e (secret re-derivable after a restart)
		if out, err := r.View(sysabi.Random, sysabi.RandomABI, "hasCommitted", e+1, id); err == nil && !out[0].(bool) {
			r.send(h, sysabi.Random, sysabi.RandomABI, "commit", crypto.Keccak256Hash(r.secret(e+1).Bytes(), be64(id), be32(e+1)))
		}
	}
	if out, err := r.View(sysabi.Random, sysabi.RandomABI, "commits", e, id); err == nil && out[0].([32]byte) != ([32]byte{}) {
		if rv, err := r.View(sysabi.Random, sysabi.RandomABI, "revealed", e, id); err == nil && !rv[0].(bool) {
			r.send(h, sysabi.Random, sysabi.RandomABI, "reveal", r.secret(e))
		}
	}
	if status == "active" {
		r.attest(h, id, v)
	}
	if status == "jailed" && e >= v.JailedUntilEpoch {
		if v.Bond.Cmp(Bond) == 0 {
			r.send(h, sysabi.Staking, sysabi.StakingABI, "unjailByDuty")
		} else {
			r.once1(fmt.Sprintf("topup/%d", e), "jail period over but bond was slashed: operator must send unjail() with the top-up",
				"id", id, "top_up_wei", new(big.Int).Sub(Bond, v.Bond))
		}
	}
	return nil
}

// attest signs the latest open checkpoint. The hash comes from this node's own state, which it
// computed by executing the blocks it verified (BLOCKHASH via EIP-2935).
func (r *Runner) attest(h int64, id uint64, v sysabi.Validator) {
	fin := r.FinInterval()
	if fin == 0 || h < 2 {
		return
	}
	cp := uint64(h-1) / fin * fin
	if cp == 0 || v.ActiveSince > cp {
		return
	}
	if out, err := r.View(sysabi.Finality, sysabi.FinalityABI, "hasAttested", cp, id); err != nil || out[0].(bool) {
		return
	}
	out, err := r.View(sysabi.Finality, sysabi.FinalityABI, "checkpoint", cp)
	if err != nil {
		return
	}
	var c struct {
		Hash        [32]byte
		Eligible    uint32
		AttestCount uint32
		IsFinal     bool
		Budget      *big.Int
	}
	if abi.ConvertType(out[0], &c); c.Hash == ([32]byte{}) {
		return
	}
	if out, err = r.View(sysabi.Finality, sysabi.FinalityABI, "digest", cp, c.Hash); err != nil {
		return
	}
	d := out[0].([32]byte)
	sig, err := crypto.Sign(d[:], r.Key)
	if err != nil {
		return
	}
	sig[64] += 27
	r.send(h, sysabi.Finality, sysabi.FinalityABI, "attest", id, cp, c.Hash, sig)
}

func (r *Runner) send(h int64, to common.Address, a abi.ABI, method string, args ...any) {
	data, err := a.Pack(method, args...)
	if err != nil {
		r.Log.Error("duty pack", "method", method, "err", err)
		return
	}
	bz, err := Sign(r.Key, r.ChainID, uint64(h)+TTL/2, to, data)
	if err != nil {
		return
	}
	switch err := r.Pool.Add(bz); {
	case err == nil:
		r.Log.Info("duty queued", "duty", method, "height", h)
	case errors.Is(err, ErrKnown):
	default:
		r.Log.Debug("duty not due", "duty", method, "height", h, "err", err)
	}
}

func (r *Runner) once1(key, msg string, kv ...any) {
	if !r.warned[key] {
		r.warned[key] = true
		r.Log.Warn(msg, kv...)
	}
}

// secret for epoch e: derived from the duty key, unknown to anyone else, bound to the network.
func (r *Runner) secret(e uint32) common.Hash {
	return crypto.Keccak256Hash(crypto.FromECDSA(r.Key), []byte("nira-rand"), common.BigToHash(r.ChainID).Bytes(), be32(e))
}

func be32(x uint32) []byte { return []byte{byte(x >> 24), byte(x >> 16), byte(x >> 8), byte(x)} }
