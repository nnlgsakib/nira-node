package nira

import (
	errorsmod "cosmossdk.io/errors"
	"github.com/cosmos/gogoproto/proto"

	sdk "github.com/cosmos/cosmos-sdk/types"
	errortypes "github.com/cosmos/cosmos-sdk/types/errors"
	authante "github.com/cosmos/cosmos-sdk/x/auth/ante"

	authkeeper "github.com/cosmos/cosmos-sdk/x/auth/keeper"
	evmante "github.com/cosmos/evm/ante"
	evmmono "github.com/cosmos/evm/ante/evm"
	feemarketkeeper "github.com/cosmos/evm/x/feemarket/keeper"
	evmkeeper "github.com/cosmos/evm/x/vm/keeper"
	evmtypes "github.com/cosmos/evm/x/vm/types"
	"github.com/ethereum/go-ethereum/common"
)

// newEthOnlyAnteHandler accepts only Ethereum transactions (MsgEthereumTx with the
// ExtensionOptionsEthereumTx option). Every Cosmos-native tx is rejected, so no native
// message can move coin or touch validator state (INV-EXEC-4, ADR-0010).
//
// SYSTEM_CALLER (0xff…fe) has no private key, so no user tx can carry it as sender
// (INV-EXEC-3); system entry points in the contracts check msg.sender == SYSTEM_CALLER.
func newEthOnlyAnteHandler(
	ak authkeeper.AccountKeeper,
	fmk feemarketkeeper.Keeper,
	ek *evmkeeper.Keeper,
	maxGasWanted uint64,
	onPending func(common.Hash),
) sdk.AnteHandler {
	ethExt := "/" + proto.MessageName(&evmtypes.ExtensionOptionsEthereumTx{})
	return func(ctx sdk.Context, tx sdk.Tx, sim bool) (sdk.Context, error) {
		ext, ok := tx.(authante.HasExtensionOptionsTx)
		if !ok || len(ext.GetExtensionOptions()) != 1 || ext.GetExtensionOptions()[0].GetTypeUrl() != ethExt {
			return ctx, errorsmod.Wrap(errortypes.ErrUnknownRequest, "only Ethereum transactions are accepted")
		}
		evmParams := ek.GetParams(ctx)
		fmParams := fmk.GetParams(ctx)
		return sdk.ChainAnteDecorators(
			evmmono.NewEVMMonoDecorator(ak, fmk, ek, maxGasWanted, &evmParams, &fmParams),
			evmante.NewTxListenerDecorator(onPending),
		)(ctx, tx, sim)
	}
}
