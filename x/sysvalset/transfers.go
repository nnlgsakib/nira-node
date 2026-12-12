package sysvalset

import (
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core"
	"github.com/ethereum/go-ethereum/core/tracing"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/core/vm"

	errorsmod "cosmossdk.io/errors"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/cosmos/evm/server/config"
	"github.com/cosmos/evm/x/vm/statedb"
	evmtypes "github.com/cosmos/evm/x/vm/types"

	"nira/sysabi"
)

// transfers collects the value-moving inner calls of one EVM call (slashes to RESERVE, claims,
// withdrawals), so JSON-RPC traces of system transactions show them as internal transactions.
// Calls inside a reverted frame are dropped: their value never moved. Observer only.
type transfers struct {
	calls []sysabi.SystemCall
	marks []int // per open frame: len(calls) when it was entered
}

func (t *transfers) enter(depth int, typ byte, from, to common.Address, _ []byte, gas uint64, value *big.Int) {
	t.marks = append(t.marks, len(t.calls))
	if depth > 0 && value != nil && value.Sign() > 0 {
		t.calls = append(t.calls, sysabi.SystemCall{Type: vm.OpCode(typ).String(), From: from, To: to,
			Value: (*hexutil.Big)(new(big.Int).Set(value)), Gas: hexutil.Uint64(gas)})
	}
}

func (t *transfers) exit(_ int, _ []byte, _ uint64, _ error, reverted bool) {
	if len(t.marks) == 0 {
		return
	}
	m := t.marks[len(t.marks)-1]
	t.marks = t.marks[:len(t.marks)-1]
	if reverted {
		t.calls = t.calls[:m]
	}
}

// callEVM is x/vm's CallEVMWithData (commit, not from a precompile) with the transfers observer
// attached: the same message, gas cap and gas metering, so the same state; the hooks only watch.
func (k *Keeper) callEVM(ctx sdk.Context, from common.Address, to *common.Address, data []byte, gasCap uint64) (*evmtypes.MsgEthereumTxResponse, []sysabi.SystemCall, error) {
	acc := k.accounts.GetAccount(ctx, sdk.AccAddress(from.Bytes()))
	if acc == nil {
		return nil, nil, fmt.Errorf("account %s does not exist", from)
	}
	gas := min(gasCap, config.DefaultGasCap, ctx.GasMeter().GasRemaining())
	msg := core.Message{From: from, To: to, Nonce: acc.GetSequence(), Value: big.NewInt(0), GasLimit: gas,
		GasPrice: big.NewInt(0), GasTipCap: big.NewInt(0), GasFeeCap: big.NewInt(0), Data: data, AccessList: ethtypes.AccessList{}}
	var t transfers
	res, err := k.evm.ApplyMessage(ctx, statedb.New(ctx, k.evm, statedb.NewEmptyTxConfig()), msg,
		&tracing.Hooks{OnEnter: t.enter, OnExit: t.exit}, true, false, true)
	if err != nil {
		return nil, nil, err
	}
	if res.Failed() {
		ctx.GasMeter().RefundGas(ctx.GasMeter().GasConsumed(), "reset the gas count")
		ctx.GasMeter().ConsumeGas(ctx.GasMeter().Limit(), "apply evm transaction")
		return res, nil, errorsmod.Wrap(evmtypes.ErrVMExecution, res.VmError)
	}
	ctx.GasMeter().ConsumeGas(res.GasUsed, "apply evm message")
	return res, t.calls, nil
}
