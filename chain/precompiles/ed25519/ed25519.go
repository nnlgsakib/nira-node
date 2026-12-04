// Package ed25519 is the Nira ed25519 verify precompile at 0x…0E25 (Q14). SystemStaking uses it
// to check that a registering operator holds the CometBFT consensus key (proof of possession).
//
//	verify(bytes32 pubKey, bytes signature, bytes message) returns (bool)
//
// Stateless, deterministic (Go crypto/ed25519, RFC 8032 cofactorless — same rule CometBFT uses
// for votes). Malformed input returns false, never an error, so callers only see true/false.
package ed25519

import (
	"crypto/ed25519"
	"math/big"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/vm"
)

var Address = common.HexToAddress("0x0000000000000000000000000000000000000E25")

const (
	baseGas    = 3_000 // ≈ ecrecover; one ed25519 verify ≈ 50 µs
	perWordGas = 12    // message hashing (SHA-512), like SHA256's per-word cost
	maxInput   = 4_096 // bounds hashing work; PoP messages are ~100 B
)

var (
	bytes32T, _ = abi.NewType("bytes32", "", nil)
	bytesT, _   = abi.NewType("bytes", "", nil)
	boolT, _    = abi.NewType("bool", "", nil)
	inArgs      = abi.Arguments{{Type: bytes32T}, {Type: bytesT}, {Type: bytesT}}
	outArgs     = abi.Arguments{{Type: boolT}}
	selector    = []byte{0, 0, 0, 0}
)

func init() {
	m := abi.NewMethod("verify", "verify", abi.Function, "view", false, false, inArgs, outArgs)
	copy(selector, m.ID)
}

type Precompile struct{}

var _ vm.PrecompiledContract = Precompile{}

func (Precompile) Address() common.Address { return Address }
func (Precompile) Name() string            { return "ED25519_VERIFY" }

func (Precompile) RequiredGas(input []byte) uint64 {
	return baseGas + perWordGas*uint64((len(input)+31)/32)
}

func (Precompile) Run(_ *vm.EVM, contract *vm.Contract, _ bool) ([]byte, error) {
	return outArgs.Pack(Verify(contract.Input))
}

// Verify decodes the ABI call and checks the signature; any malformed input is false.
func Verify(input []byte) bool {
	if len(input) < 4 || len(input) > maxInput || string(input[:4]) != string(selector) {
		return false
	}
	v, err := inArgs.Unpack(input[4:])
	if err != nil || len(v) != 3 {
		return false
	}
	pk, _ := v[0].([32]byte)
	sig, _ := v[1].([]byte)
	msg, _ := v[2].([]byte)
	if len(sig) != ed25519.SignatureSize {
		return false
	}
	return ed25519.Verify(pk[:], msg, sig)
}

// PoPMessage is the message SystemStaking checks: tag ‖ uint256(chainId) ‖ operator.
// tag is "REGISTER" or "ROTATE".
func PoPMessage(tag string, chainID uint64, operator common.Address) []byte {
	m := append([]byte(tag), common.LeftPadBytes(new(big.Int).SetUint64(chainID).Bytes(), 32)...)
	return append(m, operator.Bytes()...)
}

// CallData builds the verify() call (tests and tooling).
func CallData(pk [32]byte, sig, msg []byte) []byte {
	b, _ := inArgs.Pack(pk, sig, msg)
	return append(append([]byte{}, selector...), b...)
}
