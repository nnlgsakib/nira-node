package nira

import (
	"crypto/ecdsa"
	"math/big"
	"testing"

	"cosmossdk.io/log/v2"
	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"

	"nira/duty"
	"nira/sysabi"
	"nira/x/sysvalset"
)

// A late node (not voting, still at the halt height H) starts its own recovery as soon as relayed
// votes for H reach the quorum, and not before; votes for another height or by non-Active keys
// do not count.
func TestEarlyLateJoin(t *testing.T) {
	const H = 1674
	chainID := big.NewInt(9988991)
	keys := make([]*ecdsa.PrivateKey, 5)
	ids := map[common.Address]uint64{}
	for i := range keys {
		keys[i], _ = crypto.GenerateKey()
		ids[crypto.PubkeyToAddress(keys[i].PublicKey)] = uint64(i + 1)
	}
	view := func(h int64, _ common.Address, _ abi.ABI, method string, args ...any) ([]any, error) {
		if h != H {
			t.Fatalf("view at %d, want the halt height", h)
		}
		switch method {
		case "activeCount":
			return []any{uint32(4)}, nil // ids 1–4 Active; 5 jailed
		case "getCommittee":
			return []any{[]uint64{1, 2, 3}}, nil
		case "idOfDuty":
			return []any{ids[args[0].(common.Address)]}, nil
		case "getValidator":
			st := uint8(2) // active
			if args[0].(uint64) == 5 {
				st = 3
			}
			return []any{sysabi.Validator{Status: st}}, nil
		}
		t.Fatalf("unexpected view %s", method)
		return nil, nil
	}
	stopped := 0
	rn := &recoveryNode{home: t.TempDir(), chainID: chainID, log: log.NewNopLogger(), view: view,
		height: func() int64 { return H }, sigs: map[uint64]string{}, auto: true, stop: func() { stopped++ }}
	vote := func(i int, h int64) []byte {
		s := &duty.LocalSigner{Key: keys[i], ChainID: chainID}
		hash := common.HexToHash("0x0fb4")
		sig, err := s.SignRecovery(h, hash)
		if err != nil {
			t.Fatal(err)
		}
		return duty.EncodeRecoveryVote(h, hash, sig)
	}
	add := func(tx []byte) {
		if err := rn.Add(tx); err != errNotVoting {
			t.Fatalf("a node that is not voting must answer retry, got %v", err)
		}
	}
	if err := rn.Add(vote(0, H-1)); err != errPastVote { // a past halt: refused for good
		t.Fatalf("vote for a past halt: got %v", err)
	}
	add(vote(0, H+1)) // a halt not reached yet
	add(vote(4, H))   // jailed
	add(vote(0, H))
	add(vote(0, H)) // duplicate
	add(vote(1, H)) // 2 of 4 Active: no quorum
	if stopped != 0 || rn.state != nil {
		t.Fatal("started without a quorum")
	}
	add(vote(2, H)) // 3 of 4 Active, 3 of 3 committee
	if stopped != 1 || rn.state == nil || rn.state.Phase != sysvalset.PhaseExport || rn.state.HaltHeight != H {
		t.Fatalf("quorum of relayed votes must start the recovery: stopped %d state %+v", stopped, rn.state)
	}
	st, err := sysvalset.LoadAutoRecovery(rn.home)
	if err != nil || st == nil || st.HaltHeight != H || len(st.Votes) != 3 {
		t.Fatalf("recovery state with the 3 relayed votes not saved: %+v %v", st, err)
	}

	// after the export restart: own vote plus the saved relayed votes count at once
	st.Phase, st.StateHash, st.Vote = sysvalset.PhaseVote, common.HexToHash("0x0fb4"), vote(3, H)
	rn2 := &recoveryNode{home: rn.home, chainID: chainID, log: log.NewNopLogger(), view: view, state: st,
		height: func() int64 { return H }, sigs: map[uint64]string{}, auto: true, stop: func() { stopped++ }}
	rn2.loadPool()
	if len(rn2.sigs) != 4 || rn2.state.Votes != nil {
		t.Fatalf("saved votes not counted after the restart: %d signatures, %d left", len(rn2.sigs), len(rn2.state.Votes))
	}

	off := &recoveryNode{home: t.TempDir(), chainID: chainID, log: log.NewNopLogger(), view: view,
		height: func() int64 { return H }, sigs: map[uint64]string{}, stop: func() { stopped++ }}
	for i := 0; i < 4; i++ {
		_ = off.Add(vote(i, H))
	}
	if off.state != nil {
		t.Fatal("recovery-auto = false must not start a recovery")
	}
}

// A relayed vote for a halt this node is already past is refused for good (not a retry code), so
// CometBFT caches it and drops the relay's re-sends quietly instead of logging each one.
func TestPastVoteNoRetry(t *testing.T) {
	rn := &recoveryNode{chainID: big.NewInt(9988991), height: func() int64 { return 500 }, log: log.NewNopLogger()}
	k, _ := crypto.GenerateKey()
	s := &duty.LocalSigner{Key: k, ChainID: rn.chainID}
	vote := func(h int64) []byte {
		sig, _ := s.SignRecovery(h, common.Hash{1})
		return duty.EncodeRecoveryVote(h, common.Hash{1}, sig)
	}
	past := vote(100)
	if c := recoveryInsertCode(rn.Add(past)); c == abci.CodeTypeOK || c >= abci.CodeTypeRetry {
		t.Fatalf("vote for a past halt: code %d, want a final rejection", c)
	}
	ahead := vote(900)
	if c := recoveryInsertCode(rn.Add(ahead)); c != abci.CodeTypeRetry {
		t.Fatalf("vote for a height not reached yet: code %d, want retry", c)
	}
}
