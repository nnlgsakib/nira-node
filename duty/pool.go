package duty

import (
	"errors"
	"math/big"
	"sync"

	"github.com/ethereum/go-ethereum/common"
)

var (
	ErrKnown = errors.New("duty: already in pool")
	ErrFull  = errors.New("duty: pool full")
)

const (
	maxPool      = 8192
	maxPerSigner = 2 * MaxPerSigner // one duty key cannot crowd out the others
)

// Pool is the node-local duty mempool. Duties are admitted only if they run successfully on the
// latest state (Check), so a peer cannot fill it with duties that would do nothing; they leave it
// once included or expired. Separate from the EVM pool, which requires a gas price >= 1 wei.
type Pool struct {
	ChainID *big.Int
	Check   func(*Duty) error // runs the call on the latest state without committing
	Height  func() int64      // latest committed height

	mu       sync.Mutex
	byKey    map[common.Hash]entry
	bySigner map[common.Address]int
	fresh    [][]byte // admitted since the last Reap (gossip)
}

type entry struct {
	bz     []byte
	until  uint64
	signer common.Address
}

func (p *Pool) Add(bz []byte) error {
	d, err := Parse(bz, p.ChainID)
	if err != nil {
		return err
	}
	if !d.Live(p.Height() + 1) {
		return errors.New("duty: expired or too far ahead")
	}
	p.mu.Lock()
	_, known := p.byKey[d.Key()]
	full := len(p.byKey) >= maxPool || p.bySigner[d.Signer] >= maxPerSigner
	p.mu.Unlock()
	if known {
		return ErrKnown
	}
	if full {
		return ErrFull
	}
	if err := p.Check(d); err != nil { // outside the lock: an EVM call
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.byKey == nil {
		p.byKey, p.bySigner = map[common.Hash]entry{}, map[common.Address]int{}
	}
	if _, known = p.byKey[d.Key()]; known {
		return ErrKnown
	}
	if len(p.byKey) >= maxPool || p.bySigner[d.Signer] >= maxPerSigner { // re-check under the lock
		return ErrFull
	}
	p.byKey[d.Key()] = entry{bz, d.ValidUntil, d.Signer}
	p.bySigner[d.Signer]++
	p.fresh = append(p.fresh, bz)
	return nil
}

// Reap returns duties admitted since the last call, for gossip.
func (p *Pool) Reap() [][]byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.fresh
	p.fresh = nil
	return out
}

// Select returns live duties for a block at height h within maxBytes (proposer).
func (p *Pool) Select(h int64, maxBytes int64) (out [][]byte, size int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	per := map[common.Address]int{}
	for _, e := range p.byKey {
		if len(out) == MaxPerBlock {
			break
		}
		if !Live(e.until, h) || size+int64(len(e.bz)) > maxBytes || per[e.signer] == MaxPerSigner {
			continue
		}
		per[e.signer]++
		out = append(out, e.bz)
		size += int64(len(e.bz))
	}
	return out, size
}

// Update drops duties included in block h and everything expired by h+1.
func (p *Pool) Update(h int64, included []*Duty) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, d := range included {
		p.drop(d.Key())
	}
	for k, e := range p.byKey {
		if e.until <= uint64(h) {
			p.drop(k)
		}
	}
}

func (p *Pool) drop(k common.Hash) {
	if e, ok := p.byKey[k]; ok {
		delete(p.byKey, k)
		if p.bySigner[e.signer]--; p.bySigner[e.signer] <= 0 {
			delete(p.bySigner, e.signer)
		}
	}
}
