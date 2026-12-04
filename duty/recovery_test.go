package duty

import (
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
)

func TestRecoveryVote(t *testing.T) {
	k, _ := crypto.GenerateKey()
	s := &LocalSigner{Key: k, ChainID: big.NewInt(9988991)}
	h := common.HexToHash("0xabc")
	sig, err := s.SignRecovery(377, h)
	if err != nil {
		t.Fatal(err)
	}
	tx := EncodeRecoveryVote(377, h, sig)
	if !IsRecoveryVote(tx) || Is(tx) {
		t.Fatal("vote must be a recovery vote and not a duty tx")
	}
	v, err := ParseRecoveryVote(tx, big.NewInt(9988991))
	if err != nil || v.Signer != s.Address() || v.HaltHeight != 377 || v.StateHash != h {
		t.Fatal("round trip", err)
	}
	if v, err := ParseRecoveryVote(tx, big.NewInt(9988992)); err == nil && v.Signer == s.Address() {
		t.Fatal("a vote must not verify for another chain")
	}
	if _, err := ParseRecoveryVote(tx[:len(tx)-1], big.NewInt(9988991)); err == nil {
		t.Fatal("short vote accepted")
	}
}
