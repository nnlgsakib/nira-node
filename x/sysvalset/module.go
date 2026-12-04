package sysvalset

import (
	"context"
	"encoding/json"
	"fmt"

	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/ethereum/go-ethereum/common"

	"cosmossdk.io/core/appmodule"
	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	"github.com/grpc-ecosystem/grpc-gateway/runtime"
)

var (
	_ module.AppModuleBasic     = AppModule{}
	_ module.HasABCIGenesis     = AppModule{}
	_ module.HasABCIEndBlock    = AppModule{}
	_ appmodule.HasBeginBlocker = AppModule{}
)

type AppModule struct{ keeper *Keeper }

func NewAppModule(k *Keeper) AppModule { return AppModule{keeper: k} }

func (AppModule) Name() string                                                { return ModuleName }
func (AppModule) IsOnePerModuleType()                                         {}
func (AppModule) IsAppModule()                                                {}
func (AppModule) RegisterLegacyAminoCodec(*codec.LegacyAmino)                 {}
func (AppModule) RegisterInterfaces(codectypes.InterfaceRegistry)             {}
func (AppModule) RegisterGRPCGatewayRoutes(client.Context, *runtime.ServeMux) {}

func (AppModule) DefaultGenesis(codec.JSONCodec) json.RawMessage { return mustJSON(DefaultGenesis()) }

func (AppModule) ValidateGenesis(_ codec.JSONCodec, _ client.TxEncodingConfig, bz json.RawMessage) error {
	var gs GenesisState
	if err := json.Unmarshal(bz, &gs); err != nil {
		return fmt.Errorf("%s genesis: %w", ModuleName, err)
	}
	return gs.Validate()
}

// InitGenesis stores params, makes sure SYSTEM_CALLER exists as an account (x/vm needs its
// nonce), and returns the genesis committee as the initial CometBFT validator set.
func (am AppModule) InitGenesis(ctx sdk.Context, _ codec.JSONCodec, bz json.RawMessage) []abci.ValidatorUpdate {
	var gs GenesisState
	if err := json.Unmarshal(bz, &gs); err != nil {
		panic(err)
	}
	if err := gs.Validate(); err != nil {
		panic(err)
	}
	k := am.keeper
	k.set(ctx, keyParams, gs.Params)
	sys := sdk.AccAddress(common.HexToAddress(gs.Params.SystemCaller).Bytes())
	if k.accounts.GetAccount(ctx, sys) == nil {
		k.accounts.SetAccount(ctx, k.accounts.NewAccountWithAddress(ctx, sys))
	}
	set := gs.Validators
	if gs.Params.CommitteeContract != "" {
		restart, err := k.contractsInitialized(ctx)
		switch {
		case err != nil:
		case gs.Recovery != nil && !restart:
			err = fmt.Errorf("recovery needs exported state")
		case gs.Recovery != nil:
			set, err = k.Recover(ctx, gs.Params, *gs.Recovery) // halt recovery: new committee
		case restart:
			// restart from export: the contracts already hold the committee; keep the exported set
		default:
			set, err = k.InitChainSet(ctx, gs.Params, gs.Validators) // new chain
		}
		if err != nil {
			panic(fmt.Errorf("sysvalset genesis: %w", err))
		}
	}
	return k.applySet(ctx, set)
}

func (am AppModule) ExportGenesis(ctx sdk.Context, _ codec.JSONCodec) json.RawMessage {
	return mustJSON(GenesisState{Params: am.keeper.GetParams(ctx), Validators: am.keeper.GetSet(ctx)})
}

func (am AppModule) BeginBlock(ctx context.Context) error { return am.keeper.BeginBlock(ctx) }

func (am AppModule) EndBlock(ctx context.Context) ([]abci.ValidatorUpdate, error) {
	return am.keeper.EndBlock(ctx)
}
