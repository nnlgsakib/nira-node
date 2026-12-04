package sysvalset

import (
	"context"
	"errors"

	"cosmossdk.io/core/address"
	abci "github.com/cometbft/cometbft/abci/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"
	"github.com/ethereum/go-ethereum/common"

	evmaddress "github.com/cosmos/evm/encoding/address"
	evmtypes "github.com/cosmos/evm/x/vm/types"
)

// This file lets x/sysvalset stand in for x/staking where cosmos/evm and genutil expect
// a staking keeper (ADR-0010). There is no delegation (ADR-0004): delegation queries are empty.

var keyOperatorPrefix = []byte{0x04} // consAddr -> operator hex; append-only so a validator
// removed at height H can still be resolved as proposer at H+1/H+2 (updates apply at H+2).

func operatorKey(consAddr []byte) []byte {
	return append(append([]byte{}, keyOperatorPrefix...), consAddr...)
}

func (k *Keeper) rememberOperators(ctx context.Context, ms []Member) {
	kv := k.storeService.OpenKVStore(ctx)
	for _, m := range ms {
		if err := kv.Set(operatorKey(ConsAddr(m.PubKey)), []byte(m.Operator)); err != nil {
			panic(err)
		}
	}
}

// GetValidatorByConsAddr returns a minimal Validator whose operator is the member's EVM
// address, so x/vm can set block.coinbase.
func (k *Keeper) GetValidatorByConsAddr(ctx context.Context, consAddr sdk.ConsAddress) (stakingtypes.Validator, error) {
	bz, err := k.storeService.OpenKVStore(ctx).Get(operatorKey(consAddr))
	if err != nil {
		return stakingtypes.Validator{}, err
	}
	if bz == nil {
		return stakingtypes.Validator{}, stakingtypes.ErrNoValidatorFound
	}
	return stakingtypes.Validator{
		OperatorAddress: sdk.ValAddress(common.HexToAddress(string(bz)).Bytes()).String(),
		Status:          stakingtypes.Bonded,
	}, nil
}

func (k *Keeper) GetAllDelegatorDelegations(context.Context, sdk.AccAddress) ([]stakingtypes.Delegation, error) {
	return nil, nil
}

func (k *Keeper) GetRedelegations(context.Context, sdk.AccAddress, uint16) ([]stakingtypes.Redelegation, error) {
	return nil, nil
}

func (k *Keeper) GetAllUnbondingDelegations(context.Context, sdk.AccAddress) ([]stakingtypes.UnbondingDelegation, error) {
	return nil, nil
}

func (k *Keeper) GetHistoricalInfo(context.Context, int64) (stakingtypes.HistoricalInfo, error) {
	return stakingtypes.HistoricalInfo{}, errors.New("sysvalset: no historical info")
}

func (k *Keeper) ValidatorAddressCodec() address.Codec {
	return evmaddress.NewEvmCodec(sdk.GetConfig().GetBech32ValidatorAddrPrefix())
}

func (k *Keeper) BondDenom(context.Context) (string, error) {
	return evmtypes.GetEVMCoinDenom(), nil
}

// GenutilStaking satisfies genutil's StakingKeeper. Gentxs are not used: validators
// come from sysvalset genesis, never from x/staking messages.
type GenutilStaking struct{}

func (GenutilStaking) ApplyAndReturnValidatorSetUpdates(context.Context) ([]abci.ValidatorUpdate, error) {
	return nil, nil
}
