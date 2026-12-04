package sysvalset

import (
	"bytes"
	"testing"
)

func key(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }

// INV-BRIDGE-1: every check V1–V4 rejects; a valid set passes.
func TestValidateSet(t *testing.T) {
	prev := [][]byte{key(1), key(2), key(3)}
	cases := []struct {
		name string
		keys [][]byte
		ok   bool
	}{
		{"valid, one swapped", [][]byte{key(1), key(2), key(4)}, true},
		{"V1 empty", nil, false},
		{"V1 too big", [][]byte{key(1), key(2), key(3), key(4), key(5)}, false},
		{"V2 short key", [][]byte{key(1), key(2), make([]byte, 31)}, false},
		{"V3 duplicate", [][]byte{key(1), key(1), key(2)}, false},
		{"V4 too many added", [][]byte{key(1), key(5), key(6)}, false},
	}
	for _, c := range cases {
		err := ValidateSet(c.keys, prev, 4, 1)
		if (err == nil) != c.ok {
			t.Errorf("%s: err=%v, want ok=%v", c.name, err, c.ok)
		}
	}
}
