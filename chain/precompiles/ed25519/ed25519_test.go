package ed25519

import (
	"crypto/ed25519"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
)

func TestVerify(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	var pk [32]byte
	copy(pk[:], pub)
	msg := PoPMessage("REGISTER", 9988991, common.HexToAddress("0x1"))
	sig := ed25519.Sign(priv, msg)

	if string(selector) != string(crypto.Keccak256([]byte("verify(bytes32,bytes,bytes)"))[:4]) {
		t.Fatal("selector")
	}
	if !Verify(CallData(pk, sig, msg)) {
		t.Fatal("valid signature rejected")
	}
	bad := append([]byte{}, sig...)
	bad[0] ^= 1
	for name, in := range map[string][]byte{
		"bad sig":     CallData(pk, bad, msg),
		"other msg":   CallData(pk, sig, PoPMessage("ROTATE", 9988991, common.HexToAddress("0x1"))),
		"other chain": CallData(pk, sig, PoPMessage("REGISTER", 9988990, common.HexToAddress("0x1"))),
		"short sig":   CallData(pk, sig[:63], msg),
		"empty":       nil,
		"garbage":     []byte{1, 2, 3, 4, 5},
		"truncated":   CallData(pk, sig, msg)[:40],
	} {
		if Verify(in) {
			t.Fatal(name, "accepted")
		}
	}
	if len(msg) != 8+32+20 {
		t.Fatal("PoP message layout")
	}
}
