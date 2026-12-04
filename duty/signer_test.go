package duty

import (
	"errors"
	"math/big"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"cosmossdk.io/log/v2"
	"github.com/cometbft/cometbft/crypto/ed25519"
	"github.com/cometbft/cometbft/p2p"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
)

func TestGuard(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	g, err := LoadGuard(path)
	if err != nil {
		t.Fatal(err)
	}
	a, b := common.HexToHash("0xaa"), common.HexToHash("0xbb")
	if err := g.Check(300, a); err != nil {
		t.Fatal(err)
	}
	if err := g.Check(300, a); err != nil {
		t.Fatal("same hash again must be allowed:", err)
	}
	if err := g.Check(300, b); !errors.Is(err, ErrConflict) {
		t.Fatal("conflicting hash must be refused, got", err)
	}
	g2, _ := LoadGuard(path) // survives a restart
	if err := g2.Check(300, b); !errors.Is(err, ErrConflict) {
		t.Fatal("conflict must be refused after reload, got", err)
	}
	for h := uint64(1); h <= guardKeep; h++ {
		if err := g2.Check(1000+h, a); err != nil {
			t.Fatal(err)
		}
	}
	if err := g2.Check(500, a); !errors.Is(err, ErrConflict) { // older than the kept window
		t.Fatal("heights below the protected window must be refused, got", err)
	}
}

func TestLocalSignerAttestation(t *testing.T) {
	k, _ := crypto.GenerateKey()
	s := &LocalSigner{Key: k, ChainID: big.NewInt(9988991)}
	h := common.HexToHash("0x01")
	sig, err := s.SignAttestation(30, h)
	if err != nil {
		t.Fatal(err)
	}
	d := AttestationDigest(big.NewInt(9988991), 30, h)
	sig[64] -= 27
	pub, err := crypto.SigToPub(d[:], sig)
	if err != nil || crypto.PubkeyToAddress(*pub) != s.Address() {
		t.Fatal("attestation must recover to the duty address")
	}
}

func TestRemoteSigner(t *testing.T) {
	k, _ := crypto.GenerateKey()
	g, _ := LoadGuard(filepath.Join(t.TempDir(), "s.json"))
	local := &LocalSigner{Key: k, ChainID: big.NewInt(9988991), Guard: g}
	signerKey, nodeKey, strangerKey := ed25519.GenPrivKey(), ed25519.GenPrivKey(), ed25519.GenPrivKey()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go Serve(ln, signerKey, map[p2p.ID]bool{p2p.PubKeyToID(nodeKey.PubKey()): true}, local, log.NewNopLogger())
	sid := p2p.PubKeyToID(signerKey.PubKey())

	r, err := NewRemoteSigner("tcp://"+ln.Addr().String(), sid, nodeKey)
	if err != nil {
		t.Fatal(err)
	}
	if r.Address() != local.Address() {
		t.Fatal("remote address mismatch")
	}
	to := common.HexToAddress("0x1003")
	want, _ := local.SignEnvelope(10, to, []byte{1, 2})
	if got, err := r.SignEnvelope(10, to, []byte{1, 2}); err != nil || string(got) != string(want) {
		t.Fatal("envelope mismatch", err)
	}
	if s1, _ := local.Secret(3); func() bool { s2, err := r.Secret(3); return err != nil || s1 != s2 }() {
		t.Fatal("secret mismatch")
	}
	if _, err := r.SignAttestation(300, common.HexToHash("0xaa")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SignAttestation(300, common.HexToHash("0xbb")); err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatal("remote guard must refuse a conflicting attestation, got", err)
	}
	if _, err := NewRemoteSigner(ln.Addr().String(), sid, strangerKey); err == nil {
		t.Fatal("a node not on the allow list must be refused")
	}
	if _, err := NewRemoteSigner(ln.Addr().String(), p2p.PubKeyToID(strangerKey.PubKey()), nodeKey); err == nil {
		t.Fatal("a signer with an unexpected ID must be refused")
	}
}
