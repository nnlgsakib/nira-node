package nira

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"cosmossdk.io/log/v2"
	abci "github.com/cometbft/cometbft/abci/types"
	cmtcfg "github.com/cometbft/cometbft/config"
	"github.com/cometbft/cometbft/crypto"
	"github.com/cometbft/cometbft/crypto/ed25519"
	cmtjson "github.com/cometbft/cometbft/libs/json"
	cmtlog "github.com/cometbft/cometbft/libs/log"
	"github.com/cometbft/cometbft/privval"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	"github.com/spf13/cast"

	genutiltypes "github.com/cosmos/cosmos-sdk/x/genutil/types"

	"nira/sysabi"
)

// Doppelgänger check: the node stops when its consensus key is in use on another machine, before
// it can double-sign. It covers what priv_validator_state.json cannot: the same key on two
// running nodes, and a node restored from a backup or snapshot while the original still runs.
//
//	[nira]
//	doppelganger-check = true   # default true
//
// Presence: every node whose consensus key is registered gossips, every presenceEvery, a small
// message signed with that key and carrying a random ID made at start. A message signed with this
// node's key but with another ID, sent after this node started, means a second copy is running:
// the node stops, and the copy does the same. The node signs no vote or proposal until its
// mempool has gossiped for presenceWait, so two copies started together find each other before
// either signs. Presence messages are relayed like transactions but never go in a block.
//
// The pause needs the signing in nirad's hands: the node signs through an in-process remote
// signer (priv_validator_laddr on a unix socket). Off when priv_validator_laddr is set already (a
// real remote signer keeps its own protection). The signer holds a request during the pause
// rather than refusing it: CometBFT does not ask again after a refused vote, so a network whose
// nodes all start together (or a halt recovery) would never make a block. A held request outlives
// the node's 5 s read timeout; the node's signer client then retries (50 tries, each waiting up
// to 3 s for the signer), and the retry is signed once the pause is over.
//
// Signatures: a recent block carrying this key's commit signature above this node's own last
// signed height was signed elsewhere (a copy cut off from the presence gossip): the node stops.
const (
	presenceEvery = 3 * time.Second
	presenceWait  = 20 * time.Second
	presenceTTL   = time.Minute
	keyWatchLive  = 2 * time.Minute
)

var (
	presenceMagic = []byte("NIRAPRS1")
	presenceLen   = 8 + 8 + 16 + 32 + 64 // magic, unix time, instance ID, public key, signature
	errOwnCopy    = errors.New("presence: this node's own message")
	// dropped without fault: gossip races, startup, or a key not (yet) registered; accepted quietly
	errStale    = errors.New("presence: stale")
	errUnknown  = errors.New("presence: not a validator key")
	errNotNewer = errors.New("presence: not newer")
)

func IsPresence(bz []byte) bool { return len(bz) == presenceLen && bytes.Equal(bz[:8], presenceMagic) }

func presenceSignBytes(chainID string, ts uint64, id, pub []byte) []byte {
	b := append([]byte("nira-presence-v1"), chainID...)
	b = binary.BigEndian.AppendUint64(b, ts)
	return append(append(b, id...), pub...)
}

func keyWatchOn(v interface{ Get(string) any }) bool {
	return v.Get("nira.doppelganger-check") == nil || cast.ToBool(v.Get("nira.doppelganger-check"))
}

// stopNode stops the process once, before it can double-sign. nirad then exits with
// DoppelgangerExit, which supervisors can be told not to restart (systemd RestartPreventExitStatus).
var (
	stopOnce     sync.Once
	Doppelganger atomic.Bool
)

const DoppelgangerExit = 3

func stopNode(logger log.Logger, why string, test func()) {
	logger.Error("DOPPELGANGER: stopping so this node cannot double-sign. Stop the other machine, or keep only one copy of the keys, before starting again", "reason", why)
	if test != nil {
		test()
		return
	}
	stopOnce.Do(func() {
		Doppelganger.Store(true)
		p, _ := os.FindProcess(os.Getpid())
		if err := p.Signal(syscall.SIGTERM); err != nil { // Windows: no SIGTERM
			go func() { time.Sleep(time.Second); os.Exit(DoppelgangerExit) }()
		}
	})
}

// presence is set by `nirad start` before CometBFT loads; the app reaches it from the mempool handlers.
var presence *presenceNode

type presenceNode struct {
	key     crypto.PrivKey
	pub     []byte
	chainID string
	id      []byte // random per start
	started int64  // unix seconds
	log     log.Logger
	stop    func() // tests

	gossip  atomic.Int64 // unix nanos of the first reap: the mempool gossips from then on
	open    atomic.Bool
	tripped atomic.Bool

	mu     sync.Mutex
	last   map[string]map[string]uint64 // public key -> instance ID -> newest relayed time
	fresh  [][]byte
	sent   time.Time
	pruned time.Time
}

// presenceIDs: instance IDs relayed per key within presenceTTL (a node, its copy, restarts).
const presenceIDs = 8

// keyWatchPreStart (start command, before CometBFT loads; after the halt-recovery steps, which may
// rewrite priv_validator_state.json): serve the consensus key from an in-process signer that the
// presence check can pause, and note the consensus address for the signature check.
func keyWatchPreStart(v interface {
	Get(string) any
	Set(string, any)
}, cfg *cmtcfg.Config, logger log.Logger) error {
	if !keyWatchOn(v) || cfg.PrivValidatorListenAddr != "" {
		return nil
	}
	if _, err := os.Stat(cfg.PrivValidatorKeyFile()); err != nil {
		return nil
	}
	g, err := genutiltypes.AppGenesisFromFile(cfg.GenesisFile())
	if err != nil {
		return err
	}
	pv := privval.LoadFilePV(cfg.PrivValidatorKeyFile(), cfg.PrivValidatorStateFile())
	v.Set("nira.keywatch-cons", pv.GetAddress().String())
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	p := &presenceNode{key: pv.Key.PrivKey, pub: pv.Key.PubKey.Bytes(), chainID: g.ChainID, id: id,
		started: time.Now().Unix(), log: logger.With("module", "nira-keywatch"), last: map[string]map[string]uint64{}}

	sock := filepath.Join(cfg.DBDir(), "nira-pv.sock")
	if len(sock) > 100 { // unix socket path limit
		sock = filepath.Join(os.TempDir(), fmt.Sprintf("nira-pv-%d.sock", os.Getpid()))
	}
	_ = os.Remove(sock)
	cfg.PrivValidatorListenAddr = "unix://" + sock
	ep := privval.NewSignerDialerEndpoint(cmtlog.NewNopLogger(), privval.DialUnixFn(sock),
		privval.SignerDialerEndpointConnRetries(math.MaxInt32), privval.SignerDialerEndpointRetryWaitInterval(100*time.Millisecond))
	if err := privval.NewSignerServer(ep, g.ChainID, gatedPV{pv, p}).Start(); err != nil {
		return err
	}
	presence = p
	p.log.Info("doppelganger check: signing paused until this node has looked for another copy of its consensus key", "wait", presenceWait)
	return nil
}

// gatedPV signs only while the presence check allows it.
type gatedPV struct {
	pv *privval.FilePV
	p  *presenceNode
}

func (g gatedPV) GetPubKey() (crypto.PubKey, error) { return g.pv.GetPubKey() }

func (g gatedPV) SignVote(chainID string, vote *cmtproto.Vote) error {
	if err := g.p.hold(); err != nil {
		return err
	}
	return g.pv.SignVote(chainID, vote)
}

func (g gatedPV) SignProposal(chainID string, proposal *cmtproto.Proposal) error {
	if err := g.p.hold(); err != nil {
		return err
	}
	return g.pv.SignProposal(chainID, proposal)
}

func (p *presenceNode) gate() error {
	if p.tripped.Load() {
		return errors.New("doppelganger check: this consensus key runs on another machine; not signing")
	}
	if p.open.Load() {
		return nil
	}
	if g := p.gossip.Load(); g == 0 || time.Since(time.Unix(0, g)) < presenceWait {
		return errors.New("doppelganger check: signing paused while looking for another copy of this key")
	}
	if p.open.CompareAndSwap(false, true) {
		p.log.Info("doppelganger check passed: no other machine uses this node's consensus key; signing")
	}
	return nil
}

// hold waits out the pause. A request held longer than the node waits for an answer is refused:
// the node gave up on it and asks again.
func (p *presenceNode) hold() error {
	start := time.Now()
	for {
		err := p.gate()
		if err == nil && time.Since(start) > holdMax {
			return errors.New("doppelganger check: pause over; the node asks again")
		}
		if err == nil || p.tripped.Load() {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

const holdMax = 4 * time.Second // CometBFT's signer read timeout is 5 s

func (p *presenceNode) trip(why string) {
	if p.tripped.CompareAndSwap(false, true) {
		p.mu.Lock()
		p.sent = time.Time{} // announce at once: the other copy must stop too, not take over
		p.mu.Unlock()
		if p.stop != nil {
			stopNode(p.log, why, p.stop)
			return
		}
		// Not signing from now on, but announcing for presenceWait before exiting: a message
		// sent in the second the other copy started does not count there, and the other copy may
		// still be catching up. It hears a later one before its own pause ends and stops too.
		p.log.Error("DOPPELGANGER: another machine runs this consensus key; signing stopped, exiting after announcing it", "reason", why, "in", presenceWait)
		time.AfterFunc(presenceWait, func() { stopNode(p.log, why, nil) })
	}
}

// reap (mempool gossip, every reap interval): relayed messages, and this node's own every
// presenceEvery. Nodes whose key is not a validator's send too; peers drop those.
func (p *presenceNode) reap() [][]byte {
	now := time.Now()
	p.gossip.CompareAndSwap(0, now.UnixNano())
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.fresh
	p.fresh = nil
	if now.Sub(p.pruned) >= presenceTTL {
		p.pruned = now
		for pub, ids := range p.last {
			for id, ts := range ids {
				if now.Sub(time.Unix(int64(ts), 0)) > presenceTTL {
					delete(ids, id)
				}
			}
			if len(ids) == 0 {
				delete(p.last, pub)
			}
		}
	}
	if now.Sub(p.sent) >= presenceEvery {
		p.sent = now
		if m := p.message(uint64(now.Unix())); m != nil {
			out = append(out, m)
		}
	}
	return out
}

func (p *presenceNode) message(ts uint64) []byte {
	sig, err := p.key.Sign(presenceSignBytes(p.chainID, ts, p.id, p.pub))
	if err != nil {
		return nil
	}
	msg := binary.BigEndian.AppendUint64(append([]byte{}, presenceMagic...), ts)
	return append(append(append(msg, p.id...), p.pub...), sig...)
}

// add: a presence message from a peer. Relayed if new and from a registered key; trips on a copy.
func (p *presenceNode) add(bz []byte, registered func([]byte) bool) error {
	if !IsPresence(bz) {
		return errors.New("presence: bad format")
	}
	ts, id, pub, sig := binary.BigEndian.Uint64(bz[8:16]), bz[16:32], bz[32:64], bz[64:]
	if age := time.Since(time.Unix(int64(ts), 0)); age > presenceTTL || age < -presenceTTL {
		return errStale
	}
	own := bytes.Equal(pub, p.pub)
	// cheap checks before the signature: anyone can make signed messages with fresh keys
	if !own && !registered(pub) {
		return errUnknown
	}
	newer := func() bool { return ts > p.last[string(pub)][string(id)] }
	p.mu.Lock()
	ok := newer()
	p.mu.Unlock()
	if !own && !ok {
		return errNotNewer
	}
	if !ed25519.PubKey(pub).VerifySignature(presenceSignBytes(p.chainID, ts, id, pub), sig) {
		return errors.New("presence: bad signature")
	}
	if own {
		// a copy started earlier, or at the same time, sends after this node started; this
		// node's previous run stopped before it started
		if !bytes.Equal(id, p.id) && int64(ts) > p.started {
			p.trip("a presence message signed with this node's consensus key came from another machine")
		}
		return errOwnCopy
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !newer() {
		return errNotNewer
	}
	// relayed per key and instance: a relay keeping one message per key could keep only one of
	// two copies that send in the same second, and they would never hear each other
	ids := p.last[string(pub)]
	if ids == nil {
		ids = map[string]uint64{}
		p.last[string(pub)] = ids
	}
	if _, seen := ids[string(id)]; !seen && len(ids) >= presenceIDs {
		return errors.New("presence: too many instances of this key")
	}
	ids[string(id)] = ts
	p.fresh = append(p.fresh, bz)
	return nil
}

// validatorKeys caches the validators' consensus keys: a presence message from an unknown key
// costs a map lookup, and a reload at most every keysReload.
type validatorKeys struct {
	mu   sync.Mutex
	keys map[[32]byte]bool
	at   time.Time
}

const keysReload = 30 * time.Second

// keyRegistered: the consensus key is a validator's current key (STAKING.keysOf).
func (app *NiraApp) keyRegistered(pub []byte) bool {
	var k [32]byte
	copy(k[:], pub)
	c := &app.valKeys
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.keys[k] || time.Since(c.at) < keysReload {
		return c.keys[k]
	}
	// cache only a successful load: before the first block it fails, and caching that time
	// made the node refuse (and not relay) every peer's presence for keysReload
	if keys, err := app.loadValidatorKeys(); err == nil {
		c.keys, c.at = keys, time.Now()
	}
	return c.keys[k]
}

func (app *NiraApp) loadValidatorKeys() (map[[32]byte]bool, error) {
	h := app.LastBlockHeight() // an explicit height also works right after a restart
	view := func(method string, args ...any) ([]any, error) {
		return app.Explorer.ViewAt(h, sysabi.Staking, sysabi.StakingABI, method, args...)
	}
	out, err := view("lastId")
	if err != nil {
		return nil, err
	}
	last, keys := out[0].(uint64), map[[32]byte]bool{}
	for from := uint64(1); from <= last; from += 500 {
		ids := []uint64{}
		for id := from; id <= last && id < from+500; id++ {
			ids = append(ids, id)
		}
		out, err := view("keysOf", ids)
		if err != nil {
			return nil, err
		}
		for _, k := range out[0].([][32]byte) {
			keys[k] = true
		}
	}
	return keys, nil
}

// CometBFT logs every non-OK insert at info level, and its seen-cache already drops repeats; the
// app decides what to relay. Harmless drops answer OK so they are not logged; faults stay 1.
// Never a retry code: CometBFT caches the message and drops repeats quietly.
func presenceInsertCode(err error) uint32 {
	switch {
	case err == nil, errors.Is(err, errOwnCopy), errors.Is(err, errStale), errors.Is(err, errUnknown), errors.Is(err, errNotNewer):
		return abci.CodeTypeOK
	default:
		return 1
	}
}

// keyWatch is the signature check, after each finalized block.
type keyWatch struct {
	cons    []byte
	pvState string
	log     log.Logger
	stop    func() // tests
	done    bool
}

func (w *keyWatch) Block(req *abci.RequestFinalizeBlock) {
	if w.done || len(w.cons) == 0 || req.Height < 2 || time.Since(req.Time) > keyWatchLive {
		return // catching up: old blocks prove nothing about now
	}
	for _, v := range req.DecidedLastCommit.Votes {
		if v.BlockIdFlag != cmtproto.BlockIDFlagCommit || !bytes.Equal(v.Validator.Address, w.cons) {
			continue
		}
		if own, err := signedHeight(w.pvState); err == nil && own < req.Height-1 {
			w.done = true
			stopNode(w.log, fmt.Sprintf("this node's consensus key signed block %d on another machine; this node's last signature is at height %d", req.Height-1, own), w.stop)
		}
		return
	}
}

func signedHeight(pvState string) (int64, error) {
	bz, err := os.ReadFile(pvState)
	if err != nil {
		return 0, err
	}
	var lss privval.FilePVLastSignState
	return lss.Height, cmtjson.Unmarshal(bz, &lss)
}

// setupKeyWatch (in-process `nirad start` only).
func (app *NiraApp) setupKeyWatch(opts interface{ Get(string) any }) {
	if !cast.ToBool(opts.Get("nira.recovery-watch")) || !keyWatchOn(opts) { // not `nirad start`
		return
	}
	w := &keyWatch{pvState: cast.ToString(opts.Get("nira.recovery-pv-state")), log: app.Logger().With("module", "nira-keywatch")}
	if s := cast.ToString(opts.Get("nira.keywatch-cons")); s != "" {
		_, _ = fmt.Sscanf(s, "%X", &w.cons)
	}
	app.keyWatch = w
}
