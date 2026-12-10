package nira

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cosmossdk.io/log/v2"
	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/cometbft/cometbft/crypto/ed25519"
	cmtjson "github.com/cometbft/cometbft/libs/json"
	"github.com/cometbft/cometbft/privval"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
)

// The consensus watch stops the node only for a recent block that carries this key's signature
// above this node's own last signed height.
func TestKeyWatch(t *testing.T) {
	pv := filepath.Join(t.TempDir(), "priv_validator_state.json")
	bz, _ := cmtjson.Marshal(privval.FilePVLastSignState{Height: 10, Step: 3})
	if err := os.WriteFile(pv, bz, 0o600); err != nil {
		t.Fatal(err)
	}
	me, other := []byte{1, 2, 3}, []byte{9, 9, 9}
	block := func(h int64, age time.Duration, signer []byte, flag cmtproto.BlockIDFlag) *abci.RequestFinalizeBlock {
		return &abci.RequestFinalizeBlock{Height: h, Time: time.Now().Add(-age), DecidedLastCommit: abci.CommitInfo{Votes: []abci.VoteInfo{
			{Validator: abci.Validator{Address: signer}, BlockIdFlag: flag},
		}}}
	}
	for _, c := range []struct {
		name string
		req  *abci.RequestFinalizeBlock
		stop bool
	}{
		{"own signature at its own height", block(11, 0, me, cmtproto.BlockIDFlagCommit), false},
		{"own signature below its own height", block(5, 0, me, cmtproto.BlockIDFlagCommit), false},
		{"another validator", block(12, 0, other, cmtproto.BlockIDFlagCommit), false},
		{"absent", block(12, 0, me, cmtproto.BlockIDFlagAbsent), false},
		{"old block while catching up", block(12, 10*time.Minute, me, cmtproto.BlockIDFlagCommit), false},
		{"recent signature above its own height", block(12, 0, me, cmtproto.BlockIDFlagCommit), true},
	} {
		stopped := false
		w := &keyWatch{cons: me, pvState: pv, log: log.NewNopLogger(), stop: func() { stopped = true }}
		w.Block(c.req)
		if stopped != c.stop {
			t.Errorf("%s: stopped = %v, want %v", c.name, stopped, c.stop)
		}
	}

	// halt recovery locks the key at the highest height: never a doppelganger
	bz, _ = cmtjson.Marshal(privval.FilePVLastSignState{Height: 1 << 62})
	_ = os.WriteFile(pv, bz, 0o600)
	w := &keyWatch{cons: me, pvState: pv, log: log.NewNopLogger(), stop: func() { t.Error("stopped while locked") }}
	w.Block(block(1000, 0, me, cmtproto.BlockIDFlagCommit))
}

// Presence: a message signed with this node's consensus key but another instance ID, sent after
// this node started, stops the node; its own messages, a previous run's, and other validators'
// do not. Signing waits until the mempool has gossiped for presenceWait.
func TestPresence(t *testing.T) {
	key := ed25519.GenPrivKey()
	yes := func([]byte) bool { return true }
	node := func(id byte, started int64) (*presenceNode, *int) {
		stops := 0
		return &presenceNode{key: key, pub: key.PubKey().Bytes(), chainID: "nira_9988991-1", id: bytes.Repeat([]byte{id}, 16),
			started: started, log: log.NewNopLogger(), last: map[string]map[string]uint64{}, stop: func() { stops++ }}, &stops
	}
	now := time.Now().Unix()
	a, aStops := node(1, now-5)
	b, _ := node(2, now-5)

	if err := a.gate(); err == nil {
		t.Fatal("signs before gossiping")
	}
	own := a.reap()
	if len(own) != 1 || !IsPresence(own[0]) {
		t.Fatalf("own presence message not sent: %d", len(own))
	}
	if err := a.add(own[0], yes); err != errOwnCopy || *aStops != 0 {
		t.Fatalf("own message: err %v, stops %d", err, *aStops)
	}
	if err := a.gate(); err == nil {
		t.Fatal("signs before presenceWait")
	}
	a.gossip.Store(time.Now().Add(-presenceWait).UnixNano())
	if err := a.gate(); err != nil {
		t.Fatalf("not signing after presenceWait: %v", err)
	}
	if err := a.hold(); err != nil {
		t.Fatalf("hold after the pause: %v", err)
	}

	// a previous run of this node (it stopped before this one started)
	late, lateStops := node(1, now+10)
	if late.add(b.reap()[0], yes); *lateStops != 0 {
		t.Fatal("stopped on a previous run's message")
	}
	// a copy running now
	b.sent = time.Time{}
	if a.add(b.reap()[0], yes); *aStops != 1 || a.gate() == nil {
		t.Fatalf("copy not caught: stops %d", *aStops)
	}
	if len(a.reap()) != 1 { // keeps announcing, so the copy stops too
		t.Fatal("a stopping node went quiet")
	}

	// another validator: relayed once; unregistered keys and forged signatures are not
	other := ed25519.GenPrivKey()
	o, _ := node(3, now-5)
	o.key, o.pub = other, other.PubKey().Bytes()
	m := o.reap()[0]
	c, _ := node(4, now-5)
	if err := c.add(m, func([]byte) bool { return false }); err == nil {
		t.Fatal("relayed an unregistered key")
	}
	if err := c.add(m, yes); err != nil {
		t.Fatalf("other validator's message refused: %v", err)
	}
	if err := c.add(m, yes); err == nil {
		t.Fatal("relayed the same message twice")
	}
	c.sent = time.Now() // only the relayed message
	if r := c.reap(); len(r) != 1 || !bytes.Equal(r[0], m) {
		t.Fatal("other validator's message not relayed")
	}
	forged := append([]byte{}, m...)
	forged[20] ^= 1
	if err := c.add(forged, yes); err == nil {
		t.Fatal("forged message accepted")
	}

	// two copies of another validator's key sending in the same second: a relay passes both on,
	// so copies that are not peers still hear each other; at most presenceIDs instances per key
	ts := uint64(time.Now().Unix())
	for i := byte(1); i < presenceIDs; i++ { // instance 3 above is the first
		x, _ := node(10+i, now-5)
		x.key, x.pub = other, other.PubKey().Bytes()
		if err := c.add(x.message(ts), yes); err != nil {
			t.Fatalf("copy %d sending in the same second not relayed: %v", i, err)
		}
	}
	x, _ := node(99, now-5)
	x.key, x.pub = other, other.PubKey().Bytes()
	if err := c.add(x.message(ts), yes); err == nil {
		t.Fatal("unbounded instances of one key relayed")
	}
	// a copy of this node's own key is checked even when the validator set cannot be read
	d, dStops := node(5, now-5)
	if d.add(x.message(ts), func([]byte) bool { return false }); *dStops != 0 {
		t.Fatal("stopped on another key")
	}
	e, _ := node(6, now-5)
	if d.add(e.message(ts), func([]byte) bool { return false }); *dStops != 1 {
		t.Fatal("copy not caught without the validator set")
	}
}

// Harmless drops answer OK (CometBFT logs every non-OK insert); faults stay 1, never retry.
func TestPresenceInsertCode(t *testing.T) {
	for _, err := range []error{nil, errOwnCopy, errStale, errUnknown, errNotNewer} {
		if presenceInsertCode(err) != abci.CodeTypeOK {
			t.Fatalf("%v: not OK", err)
		}
	}
	if presenceInsertCode(errors.New("presence: bad signature")) != 1 {
		t.Fatal("a bad signature must be refused")
	}
}
