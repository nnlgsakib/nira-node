package duty

import (
	"encoding/binary"
	"errors"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
)

// Recovery votes (automatic halt recovery, x/sysvalset/recovery_auto.go): a duty key's signature
// over RecoveryDigest, gossiped through the mempool while the chain is halted. Never part of a
// block: PrepareProposal drops them, ProcessProposal rejects a block that has one.
//
// Wire format: RecoveryMagic(8) | haltHeight(8, big endian) | stateHash(32) | sig(65, v in {0,1}).
var RecoveryMagic = []byte{0x00, 'N', 'I', 'R', 'A', 'R', 'V', '1'}

const recoveryVoteLen = 8 + 8 + 32 + 65

type RecoveryVote struct {
	HaltHeight int64
	StateHash  common.Hash
	Sig        []byte // 65 bytes, v in {0,1}
	Signer     common.Address
}

// RecoveryDigest = keccak256("nira-recovery-v1" ‖ chainId (32) ‖ haltHeight (8) ‖ stateHash): what
// a validator signs to restart the chain halted at haltHeight from the state with stateHash.
func RecoveryDigest(chainID *big.Int, haltHeight int64, stateHash [32]byte) common.Hash {
	return crypto.Keccak256Hash([]byte("nira-recovery-v1"), common.LeftPadBytes(chainID.Bytes(), 32),
		binary.BigEndian.AppendUint64(nil, uint64(haltHeight)), stateHash[:])
}

func IsRecoveryVote(bz []byte) bool { return len(bz) >= 8 && string(bz[:8]) == string(RecoveryMagic) }

func EncodeRecoveryVote(haltHeight int64, stateHash common.Hash, sig []byte) []byte {
	out := append(append([]byte{}, RecoveryMagic...), be64(uint64(haltHeight))...)
	return append(append(out, stateHash.Bytes()...), sig...)
}

// ParseRecoveryVote checks the format and recovers the signer (low-s only).
func ParseRecoveryVote(bz []byte, chainID *big.Int) (*RecoveryVote, error) {
	if !IsRecoveryVote(bz) || len(bz) != recoveryVoteLen {
		return nil, errors.New("recovery vote: bad length")
	}
	v := &RecoveryVote{HaltHeight: int64(binary.BigEndian.Uint64(bz[8:16])), StateHash: common.BytesToHash(bz[16:48]), Sig: bz[48:]}
	if v.HaltHeight < 1 {
		return nil, errors.New("recovery vote: bad height")
	}
	if !crypto.ValidateSignatureValues(v.Sig[64], new(big.Int).SetBytes(v.Sig[:32]), new(big.Int).SetBytes(v.Sig[32:64]), true) {
		return nil, errors.New("recovery vote: bad signature values")
	}
	pub, err := crypto.SigToPub(RecoveryDigest(chainID, v.HaltHeight, v.StateHash).Bytes(), v.Sig)
	if err != nil {
		return nil, err
	}
	v.Signer = crypto.PubkeyToAddress(*pub)
	return v, nil
}
