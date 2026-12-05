package sysvalset

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cosmossdk.io/log/v2"
	cmtjson "github.com/cometbft/cometbft/libs/json"
	"github.com/cometbft/cometbft/privval"
)

func TestRecoveryQuorum(t *testing.T) {
	ids := func(xs ...uint64) map[uint64]bool {
		m := map[uint64]bool{}
		for _, x := range xs {
			m[x] = true
		}
		return m
	}
	committee := []uint64{1, 2, 3, 4, 5, 6, 7}
	// 9 active: 7 signers > 2/3; committee members among them decide
	if err := RecoveryQuorum(ids(1, 2, 3, 8, 9, 10, 11), 9, committee); err != nil {
		t.Fatal("3 of 7 committee members (> 1/3) must pass:", err)
	}
	if err := RecoveryQuorum(ids(1, 2, 8, 9, 10, 11, 12), 9, committee); err == nil {
		t.Fatal("2 of 7 committee members (<= 1/3) must fail")
	}
	if err := RecoveryQuorum(ids(1, 2, 3, 4, 5, 6), 9, committee); err == nil {
		t.Fatal("6 of 9 active (= 2/3) must fail")
	}
}

func readLSS(t *testing.T, path string) privval.FilePVLastSignState {
	bz, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var s privval.FilePVLastSignState
	if err := cmtjson.Unmarshal(bz, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

// The lock makes CometBFT refuse every height; unlock and apply restore the real state.
func TestConsensusKeyLock(t *testing.T) {
	home := t.TempDir()
	data := filepath.Join(home, "data")
	pv := filepath.Join(data, "priv_validator_state.json")
	_ = os.MkdirAll(data, 0o700)
	_ = os.MkdirAll(RecoveryDir(home), 0o700)
	orig, _ := cmtjson.MarshalIndent(privval.FilePVLastSignState{Height: 376, Round: 0, Step: 3}, "", "  ")
	if err := os.WriteFile(pv, orig, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := lockConsensusKey(home, pv); err != nil {
		t.Fatal(err)
	}
	if s := readLSS(t, pv); s.Height != math.MaxInt64 {
		t.Fatal("locked state must be the highest height")
	}
	if _, err := s(readLSS(t, pv)).CheckHRS(1_000_000, 0, 1); err == nil {
		t.Fatal("CometBFT must refuse to sign while locked")
	}
	if err := lockConsensusKey(home, pv); err != nil { // second lock keeps the real state
		t.Fatal(err)
	}
	if err := UnlockRecovery(home, pv); err != nil {
		t.Fatal(err)
	}
	if s := readLSS(t, pv); s.Height != 376 {
		t.Fatal("unlock must restore the real state, got", s.Height)
	}
	if _, err := os.Stat(RecoveryDir(home)); !os.IsNotExist(err) {
		t.Fatal("unlock must remove the recovery files")
	}
}

func s(l privval.FilePVLastSignState) *privval.FilePVLastSignState { return &l }

func TestRecoveryApply(t *testing.T) {
	home := t.TempDir()
	data, cfg := filepath.Join(home, "data"), filepath.Join(home, "config")
	pv, gen := filepath.Join(data, "priv_validator_state.json"), filepath.Join(cfg, "genesis.json")
	for _, d := range []string{data, cfg, RecoveryDir(home)} {
		_ = os.MkdirAll(d, 0o700)
	}
	orig, _ := cmtjson.MarshalIndent(privval.FilePVLastSignState{Height: 377, Step: 2}, "", "  ")
	_ = os.WriteFile(pv, orig, 0o600)
	_ = os.WriteFile(filepath.Join(data, "duty_sign_state.json"), []byte(`{"g":1}`), 0o600)
	_ = os.WriteFile(gen, []byte("old"), 0o644)
	_ = os.WriteFile(recoveryFile(home, "genesis.json"), []byte("new"), 0o644)
	if err := lockConsensusKey(home, pv); err != nil {
		t.Fatal(err)
	}
	r := &AutoRecovery{Phase: PhaseApply, HaltHeight: 377}
	if err := r.Save(home); err != nil {
		t.Fatal(err)
	}
	if err := RecoveryPreStart(home, pv, data, "goleveldb", gen, nil, log.NewNopLogger()); err != nil {
		t.Fatal(err)
	}
	if s := readLSS(t, pv); s.Height != 377 {
		t.Fatal("recovered chain must start with the real consensus-key state, got", s.Height)
	}
	if bz, _ := os.ReadFile(gen); string(bz) != "new" {
		t.Fatal("recovery genesis not installed")
	}
	if bz, _ := os.ReadFile(gen + ".halt-377"); string(bz) != "old" {
		t.Fatal("old genesis not kept")
	}
	if bz, _ := os.ReadFile(filepath.Join(data, "duty_sign_state.json")); string(bz) != `{"g":1}` {
		t.Fatal("duty guard not carried over")
	}
	if _, err := os.Stat(filepath.Join(data+".halt-377", "priv_validator_state.json")); err != nil {
		t.Fatal("old data not kept")
	}
	if r, _ := LoadAutoRecovery(home); r != nil {
		t.Fatal("recovery must be finished")
	}
}

// The recovery genesis starts one second after the halt block (never earlier: block.timestamp
// must not go back), and the halt time and hash are part of the signed state.
func TestPrepareRecoveryGenesisTime(t *testing.T) {
	dir := t.TempDir()
	in, out := filepath.Join(dir, "export.json"), filepath.Join(dir, "recovery.json")
	app, _ := json.Marshal(map[string]any{ModuleName: GenesisState{Params: DefaultParams()}})
	g, _ := json.Marshal(map[string]any{"genesis_time": "2020-01-01T00:00:00Z", "initial_height": "101", "app_state": json.RawMessage(app),
		"consensus": map[string]any{"validators": []any{}}})
	if err := os.WriteFile(in, g, 0o600); err != nil {
		t.Fatal(err)
	}
	halt := time.Date(2026, 12, 5, 2, 7, 6, 123, time.UTC)
	hash := bytes.Repeat([]byte{0xab}, 32)
	if err := PrepareRecovery(in, out, 100, halt, nil); err == nil {
		t.Fatal("accepted a recovery without the halt block hash")
	}
	if err := PrepareRecovery(in, out, 100, halt, hash); err != nil {
		t.Fatal(err)
	}
	gen, gs, err := readGenesis(out)
	if err != nil {
		t.Fatal(err)
	}
	var gt time.Time
	if err := json.Unmarshal(gen["genesis_time"], &gt); err != nil || !gt.Equal(halt.Add(time.Second)) {
		t.Fatalf("genesis_time %v (%v), want halt + 1s", gt, err)
	}
	if !gs.Recovery.HaltTime.Equal(halt) || !bytes.Equal(gs.Recovery.HaltBlockHash, hash) {
		t.Fatalf("record %+v", gs.Recovery)
	}
	h1, _ := RecoveryStateHashOf(out)
	gs.Recovery.HaltTime = halt.Add(time.Hour) // a different halt time is a different signed state
	if err := writeGenesis(out, gen, gs); err != nil {
		t.Fatal(err)
	}
	if h2, _ := RecoveryStateHashOf(out); h1 == h2 {
		t.Fatal("halt time not covered by the state hash")
	}
}
