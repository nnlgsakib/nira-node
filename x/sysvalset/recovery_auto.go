package sysvalset

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"

	"cosmossdk.io/log/v2"
	cmtjson "github.com/cometbft/cometbft/libs/json"
	"github.com/cometbft/cometbft/libs/protoio"
	"github.com/cometbft/cometbft/privval"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"

	"nira/duty"
)

// Automatic halt recovery: the manual `nirad recovery` steps, run by the node itself.
//
//  1. No block for [nira] recovery-halt-timeout: the node writes <home>/recovery/state.json
//     {phase: export, halt_height: H} and shuts down; its supervisor starts it again.
//  2. RecoveryPreStart, before CometBFT loads: `nirad export` (state at H), recovery genesis,
//     recovery vote signed with the duty key, then the consensus-key lock: priv_validator_state
//     is set to the highest height, so CometBFT refuses to sign anything on the halted chain
//     (the real state is kept in recovery/). Phase vote.
//  3. The node runs on the halted chain only to gossip and collect votes for (H, state hash).
//     At the quorum InitChain checks (RecoveryQuorum) it writes them into the genesis (phase
//     apply) and shuts down.
//  4. RecoveryPreStart: data → data.halt-H, genesis installed (old one kept as
//     genesis.halt-H.json), real priv_validator_state restored; the recovered chain starts at H+2.
//
// If the halted chain makes a block above H meanwhile, the node unlocks (UnlockRecovery) and
// restarts. A node that precommitted a block above H does not vote (phase declined): that block
// may have a commit somewhere, and only operators can tell.

const (
	PhaseExport   = "export"
	PhaseVote     = "vote"
	PhaseApply    = "apply"
	PhaseDeclined = "declined"
)

type AutoRecovery struct {
	Phase      string        `json:"phase"`
	HaltHeight int64         `json:"halt_height"`
	StateHash  common.Hash   `json:"state_hash"`
	Vote       hexutil.Bytes `json:"vote,omitempty"` // this node's vote tx (duty.EncodeRecoveryVote)
	// phase apply: the quorum, relayed after the restart; before (late join): the relayed votes that
	// started this recovery, counted as soon as the node votes
	Votes []hexutil.Bytes `json:"votes,omitempty"`
}

func RecoveryDir(home string) string { return filepath.Join(home, "recovery") }

func recoveryFile(home, name string) string { return filepath.Join(RecoveryDir(home), name) }

// LoadAutoRecovery returns nil, nil when no recovery is in progress.
func LoadAutoRecovery(home string) (*AutoRecovery, error) {
	bz, err := os.ReadFile(recoveryFile(home, "state.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r AutoRecovery
	return &r, json.Unmarshal(bz, &r)
}

func (r *AutoRecovery) Save(home string) error {
	if err := os.MkdirAll(RecoveryDir(home), 0o700); err != nil {
		return err
	}
	bz, _ := json.MarshalIndent(r, "", "  ")
	tmp := recoveryFile(home, "state.json.tmp")
	if err := os.WriteFile(tmp, bz, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, recoveryFile(home, "state.json"))
}

// RecoveryPreStart runs the restart-time steps of the current phase. pvState is CometBFT's
// priv_validator_state_file, dataDir its db_dir, genFile its genesis_file; signer may be nil
// (no duty key: the node follows the recovery without voting).
func RecoveryPreStart(home, pvState, dataDir, dbBackend, genFile string, signer func() (duty.Signer, error), logger log.Logger) error {
	r, err := LoadAutoRecovery(home)
	if err != nil || r == nil {
		return err
	}
	switch r.Phase {
	case PhaseExport:
		return recoveryExport(home, pvState, dataDir, dbBackend, r, signer, logger)
	case PhaseApply:
		return recoveryApply(home, pvState, dataDir, genFile, r, logger)
	}
	return nil
}

func recoveryExport(home, pvState, dataDir, dbBackend string, r *AutoRecovery, signer func() (duty.Signer, error), logger log.Logger) error {
	logger.Warn("halt recovery: exporting the state of the halted chain", "halt_height", r.HaltHeight)
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exp, gen := recoveryFile(home, "export.json"), recoveryFile(home, "genesis.json")
	cmd := exec.Command(exe, "export", "--home", home, "--output-document", exp)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("halt recovery: export: %w", err)
	}
	defer os.Remove(exp)
	var head struct {
		InitialHeight json.Number `json:"initial_height"`
	}
	bz, err := os.ReadFile(exp)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(bz, &head); err != nil {
		return err
	}
	if h, _ := strconv.ParseInt(head.InitialHeight.String(), 10, 64); h != r.HaltHeight+1 {
		logger.Error("halt recovery: state is not at the halt height; abandoned", "halt_height", r.HaltHeight, "export_initial_height", h)
		return os.RemoveAll(RecoveryDir(home))
	}
	t, hash, err := HaltBlock(dataDir, dbBackend, r.HaltHeight)
	if err != nil {
		return err
	}
	if err := PrepareRecovery(exp, gen, r.HaltHeight, t, hash); err != nil {
		return err
	}
	if r.StateHash, err = RecoveryStateHashOf(gen); err != nil {
		return err
	}
	above, err := precommittedAbove(pvState, r.HaltHeight)
	if err != nil {
		return err
	}
	if above {
		r.Phase = PhaseDeclined
		logger.Error("halt recovery: this node precommitted a block above the halt height, so that block may be committed; not voting — operators must decide (docs: halt recovery)", "halt_height", r.HaltHeight)
		return r.Save(home)
	}
	if signer != nil {
		s, err := signer()
		if err != nil {
			return fmt.Errorf("halt recovery: duty signer: %w", err)
		}
		sig, err := s.SignRecovery(r.HaltHeight, r.StateHash)
		if err != nil {
			return fmt.Errorf("halt recovery: sign: %w", err)
		}
		r.Vote = duty.EncodeRecoveryVote(r.HaltHeight, r.StateHash, sig)
	}
	if err := lockConsensusKey(home, pvState); err != nil {
		return err
	}
	r.Phase = PhaseVote
	logger.Warn("halt recovery: voted and locked the consensus key; collecting votes", "halt_height", r.HaltHeight,
		"state_hash", r.StateHash, "voted", r.Vote != nil)
	return r.Save(home)
}

// lockConsensusKey keeps the real priv_validator_state in recovery/ (once) and replaces it with
// the highest height: CometBFT's own double-sign protection then refuses every vote and proposal.
func lockConsensusKey(home, pvState string) error {
	saved := recoveryFile(home, "priv_validator_state.json")
	if _, err := os.Stat(saved); errors.Is(err, os.ErrNotExist) {
		bz, err := os.ReadFile(pvState)
		if err != nil {
			return err
		}
		if err := os.WriteFile(saved, bz, 0o600); err != nil {
			return err
		}
	}
	bz, err := cmtjson.MarshalIndent(privval.FilePVLastSignState{Height: math.MaxInt64}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(pvState, bz, 0o600)
}

// precommittedAbove: the last thing this consensus key signed is a precommit for a block above h.
func precommittedAbove(pvState string, h int64) (bool, error) {
	bz, err := os.ReadFile(pvState)
	if err != nil {
		return false, err
	}
	var lss privval.FilePVLastSignState
	if err := cmtjson.Unmarshal(bz, &lss); err != nil {
		return false, err
	}
	if lss.Height <= h || lss.Step != 3 || len(lss.SignBytes) == 0 {
		return false, nil
	}
	var v cmtproto.CanonicalVote
	if err := protoio.UnmarshalDelimited(lss.SignBytes, &v); err != nil {
		return true, nil // cannot tell: assume it did
	}
	return v.BlockID != nil && len(v.BlockID.Hash) > 0, nil
}

func recoveryApply(home, pvState, dataDir, genFile string, r *AutoRecovery, logger log.Logger) error {
	suffix := fmt.Sprintf(".halt-%d", r.HaltHeight)
	saved, err := os.ReadFile(recoveryFile(home, "priv_validator_state.json"))
	if err != nil {
		return err
	}
	if err := os.Rename(dataDir, dataDir+suffix); err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(pvState), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(pvState, saved, 0o600); err != nil { // real state: heights ≤ H+1 < H+2
		return err
	}
	if bz, err := os.ReadFile(filepath.Join(dataDir+suffix, "duty_sign_state.json")); err == nil {
		if err := os.WriteFile(duty.GuardFile(home), bz, 0o600); err != nil {
			return err
		}
	}
	if err := os.Rename(genFile, genFile+suffix); err != nil {
		return err
	}
	gen, err := os.ReadFile(recoveryFile(home, "genesis.json"))
	if err != nil {
		return err
	}
	if err := os.WriteFile(genFile, gen, 0o644); err != nil {
		return err
	}
	logger.Warn("halt recovery: recovered genesis installed; starting the recovered chain", "initial_height", r.HaltHeight+2,
		"old_data", dataDir+suffix, "old_genesis", genFile+suffix)
	return os.Rename(RecoveryDir(home), RecoveryDir(home)+suffix)
}

// UnlockRecovery restores the real priv_validator_state and removes the recovery files.
func UnlockRecovery(home, pvState string) error {
	if bz, err := os.ReadFile(recoveryFile(home, "priv_validator_state.json")); err == nil {
		if err := os.WriteFile(pvState, bz, 0o600); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.RemoveAll(RecoveryDir(home))
}

// FinishRecovery writes the collected votes into the recovery genesis; the next start applies it.
func FinishRecovery(home string, r *AutoRecovery, sigs []string, votes [][]byte) error {
	if _, err := AddRecoverySignatures(recoveryFile(home, "genesis.json"), sigs); err != nil {
		return err
	}
	r.Phase = PhaseApply
	for _, v := range votes {
		r.Votes = append(r.Votes, v)
	}
	return r.Save(home)
}

// LastRecovery is the most recent recovery this node applied (recovery.halt-H), or nil.
func LastRecovery(home string) *AutoRecovery {
	dirs, _ := filepath.Glob(RecoveryDir(home) + ".halt-*")
	var last *AutoRecovery
	for _, d := range dirs {
		bz, err := os.ReadFile(filepath.Join(d, "state.json"))
		var r AutoRecovery
		if err == nil && json.Unmarshal(bz, &r) == nil && (last == nil || r.HaltHeight > last.HaltHeight) {
			last = &r
		}
	}
	return last
}
