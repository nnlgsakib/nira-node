package sysvalset

import (
	"math/big"
	"testing"
)

func TestRecoveryStateHash(t *testing.T) {
	a := `{"bank":{"x":1},"sysvalset":{"params":{},"validators":[],"recovery":{"halt_height":7,"signatures":["0x01"]}}}`
	b := "{\n \"sysvalset\": {\"recovery\": {\"halt_height\": 7, \"signatures\": [\"0x02\", \"0x03\"]}, \"params\": {}, \"validators\": []},\n \"bank\": {\"x\": 1}\n}"
	c := `{"bank":{"x":2},"sysvalset":{"params":{},"validators":[],"recovery":{"halt_height":7,"signatures":[]}}}`
	ha, err := RecoveryStateHash([]byte(a))
	if err != nil {
		t.Fatal(err)
	}
	if hb, _ := RecoveryStateHash([]byte(b)); hb != ha {
		t.Fatal("hash must ignore signatures, whitespace and key order")
	}
	if hc, _ := RecoveryStateHash([]byte(c)); hc == ha {
		t.Fatal("hash must cover the state")
	}
	if _, err := RecoveryStateHash([]byte(`{"sysvalset":{"params":{}}}`)); err == nil {
		t.Fatal("no recovery: error")
	}
	if RecoveryDigest(big.NewInt(1), 7, ha) == RecoveryDigest(big.NewInt(2), 7, ha) ||
		RecoveryDigest(big.NewInt(1), 7, ha) == RecoveryDigest(big.NewInt(1), 8, ha) {
		t.Fatal("digest must bind chain id and halt height")
	}
}
