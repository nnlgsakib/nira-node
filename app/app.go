package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"os"
	goruntime "runtime"
	"time"

	"github.com/ethereum/go-ethereum/common"
	corevm "github.com/ethereum/go-ethereum/core/vm"
	"github.com/spf13/cast"

	// Force-load the tracer engines to trigger registration due to Go-Ethereum v1.10.15 changes
	_ "github.com/ethereum/go-ethereum/eth/tracers/js"
	_ "github.com/ethereum/go-ethereum/eth/tracers/native"

	abci "github.com/cometbft/cometbft/abci/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"

	dbm "github.com/cosmos/cosmos-db"
	evmencoding "github.com/cosmos/evm/encoding"
	evmaddress "github.com/cosmos/evm/encoding/address"
	evmmempool "github.com/cosmos/evm/mempool"
	cosmosevmserver "github.com/cosmos/evm/server"
	srvflags "github.com/cosmos/evm/server/flags"
	"github.com/cosmos/evm/utils"
	"github.com/cosmos/evm/x/feemarket"
	feemarketkeeper "github.com/cosmos/evm/x/feemarket/keeper"
	feemarkettypes "github.com/cosmos/evm/x/feemarket/types"
	"github.com/cosmos/evm/x/vm"
	evmkeeper "github.com/cosmos/evm/x/vm/keeper"
	vmrunner "github.com/cosmos/evm/x/vm/runner"
	evmtypes "github.com/cosmos/evm/x/vm/types"
	"github.com/cosmos/gogoproto/proto"

	autocliv1 "cosmossdk.io/api/cosmos/autocli/v1"
	reflectionv1 "cosmossdk.io/api/cosmos/reflection/v1"
	"cosmossdk.io/client/v2/autocli"
	"cosmossdk.io/core/appmodule"
	"cosmossdk.io/log/v2"

	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/baseapp/txnrunner"
	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/client/grpc/cmtservice"
	"github.com/cosmos/cosmos-sdk/client/grpc/node"
	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/runtime"
	runtimeservices "github.com/cosmos/cosmos-sdk/runtime/services"
	sdkserver "github.com/cosmos/cosmos-sdk/server"
	"github.com/cosmos/cosmos-sdk/server/api"
	"github.com/cosmos/cosmos-sdk/server/config"
	servertypes "github.com/cosmos/cosmos-sdk/server/types"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkmempool "github.com/cosmos/cosmos-sdk/types/mempool"
	"github.com/cosmos/cosmos-sdk/types/module"
	"github.com/cosmos/cosmos-sdk/types/msgservice"
	"github.com/cosmos/cosmos-sdk/version"
	"github.com/cosmos/cosmos-sdk/x/auth"
	authkeeper "github.com/cosmos/cosmos-sdk/x/auth/keeper"
	"github.com/cosmos/cosmos-sdk/x/auth/posthandler"
	authsims "github.com/cosmos/cosmos-sdk/x/auth/simulation"
	authtx "github.com/cosmos/cosmos-sdk/x/auth/tx"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	"github.com/cosmos/cosmos-sdk/x/bank"
	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	"github.com/cosmos/cosmos-sdk/x/consensus"
	consensusparamkeeper "github.com/cosmos/cosmos-sdk/x/consensus/keeper"
	consensusparamtypes "github.com/cosmos/cosmos-sdk/x/consensus/types"
	"github.com/cosmos/cosmos-sdk/x/genutil"
	genutiltypes "github.com/cosmos/cosmos-sdk/x/genutil/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"
	"github.com/cosmos/cosmos-sdk/x/upgrade"
	upgradekeeper "github.com/cosmos/cosmos-sdk/x/upgrade/keeper"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"

	evmconfig "nira/config"
	"nira/duty"
	"nira/explorer"
	ed25519pc "nira/precompiles/ed25519"
	"nira/x/sysvalset"
)

func init() {
	// 18-decimal native coin (atto units)
	sdk.DefaultPowerReduction = utils.AttoPowerReduction
	defaultNodeHome = evmconfig.MustGetDefaultNodeHome()
}

const appName = "nirad"

var defaultNodeHome string

var (
	_ runtime.AppI                = (*NiraApp)(nil)
	_ cosmosevmserver.Application = (*NiraApp)(nil)
)

// NiraApp is the chain application. Module set per ADR-0010: auth, bank, consensus, upgrade,
// genutil (genesis tooling only), vm, feemarket, sysvalset. No staking, distribution,
// slashing, mint, gov, evidence, erc20, IBC, authz, feegrant, vesting.
type NiraApp struct {
	*baseapp.BaseApp

	legacyAmino       *codec.LegacyAmino
	appCodec          codec.Codec
	interfaceRegistry types.InterfaceRegistry
	txConfig          client.TxConfig

	pendingTxListeners []func(common.Hash)

	keys  map[string]*storetypes.KVStoreKey
	oKeys map[string]*storetypes.ObjectStoreKey

	AccountKeeper         authkeeper.AccountKeeper
	BankKeeper            bankkeeper.Keeper
	UpgradeKeeper         *upgradekeeper.Keeper
	ConsensusParamsKeeper consensusparamkeeper.Keeper
	FeeMarketKeeper       feemarketkeeper.Keeper
	EVMKeeper             *evmkeeper.Keeper
	SysValSetKeeper       *sysvalset.Keeper
	Explorer              *explorer.Service // /nira/v1 REST + nira_* JSON-RPC
	EVMMempool            sdkmempool.ExtMempool
	evmChainID            uint64
	dutyPool              *duty.Pool
	dutyRunner            *duty.Runner
	recovery              *recoveryNode // nil unless `nirad start`
	keyWatch              *keyWatch     // nil unless `nirad start` with doppelganger-check
	valKeys               validatorKeys // validators' consensus keys (keyRegistered)

	ModuleManager      *module.Manager
	BasicModuleManager module.BasicManager
	configurator       module.Configurator
}

// noErc20 satisfies x/vm's Erc20Keeper: there are no ERC-20 precompiles on this chain.
type noErc20 struct{}

func (noErc20) GetERC20PrecompileInstance(sdk.Context, common.Address) (corevm.PrecompiledContract, bool, error) {
	return nil, false, nil
}

func NewNiraApp(
	logger log.Logger,
	db dbm.DB,
	loadLatest bool,
	appOpts servertypes.AppOptions,
	baseAppOptions ...func(*baseapp.BaseApp),
) *NiraApp {
	evmChainID := cast.ToUint64(appOpts.Get(srvflags.EVMChainID))
	encodingConfig := evmencoding.MakeConfig(evmChainID)

	appCodec := encodingConfig.Codec
	legacyAmino := encodingConfig.Amino
	interfaceRegistry := encodingConfig.InterfaceRegistry
	txConfig := encodingConfig.TxConfig
	txDecoder := encodingConfig.TxConfig.TxDecoder()

	baseAppOptions = append(baseAppOptions, baseapp.SetOptimisticExecution())
	bApp := baseapp.NewBaseApp(appName, logger, db, txDecoder, baseAppOptions...)
	bApp.SetVersion(version.Version)
	// The EVM chain ID signs every transaction: refuse to start if app.toml disagrees with the
	// chain ID ("nira_<evm id>-<rev>"). Empty chain IDs (CLI helpers) skip the check.
	if id, err := evmconfig.EVMChainIDFromChainID(bApp.ChainID()); err == nil && id != evmChainID {
		panic(fmt.Sprintf("app.toml evm-chain-id %d does not match chain id %s (want %d)", evmChainID, bApp.ChainID(), id))
	}
	bApp.SetInterfaceRegistry(interfaceRegistry)
	bApp.SetTxEncoder(txConfig.TxEncoder())

	keys := storetypes.NewKVStoreKeys(
		authtypes.StoreKey, banktypes.StoreKey, consensusparamtypes.StoreKey, upgradetypes.StoreKey,
		evmtypes.StoreKey, feemarkettypes.StoreKey, sysvalset.ModuleName,
	)
	oKeys := storetypes.NewObjectStoreKeys(banktypes.ObjectStoreKey, evmtypes.ObjectKey)

	var nonTransientKeys []storetypes.StoreKey
	for _, k := range keys {
		nonTransientKeys = append(nonTransientKeys, k)
	}
	for _, k := range oKeys {
		nonTransientKeys = append(nonTransientKeys, k)
	}

	bApp.SetDisableBlockGasMeter(true)

	if err := bApp.RegisterStreamingServices(appOpts, keys); err != nil {
		fmt.Printf("failed to load state streaming: %s", err)
		os.Exit(1)
	}

	app := &NiraApp{
		BaseApp:           bApp,
		evmChainID:        evmChainID,
		legacyAmino:       legacyAmino,
		appCodec:          appCodec,
		txConfig:          txConfig,
		interfaceRegistry: interfaceRegistry,
		keys:              keys,
		oKeys:             oKeys,
	}

	// Authority for module params: the gov module address, which no one controls because
	// x/gov is not installed. Params change only in upgrade handlers (ADR-0005).
	authAddr := authtypes.NewModuleAddress(govtypes.ModuleName).String()

	app.ConsensusParamsKeeper = consensusparamkeeper.NewKeeper(
		appCodec, runtime.NewKVStoreService(keys[consensusparamtypes.StoreKey]), authAddr, runtime.EventService{},
	)
	bApp.SetParamStore(app.ConsensusParamsKeeper.ParamsStore)

	app.AccountKeeper = authkeeper.NewAccountKeeper(
		appCodec, runtime.NewKVStoreService(keys[authtypes.StoreKey]),
		authtypes.ProtoBaseAccount, evmconfig.GetMaccPerms(),
		evmaddress.NewEvmCodec(sdk.GetConfig().GetBech32AccountAddrPrefix()),
		sdk.GetConfig().GetBech32AccountAddrPrefix(),
		authAddr,
	)

	app.BankKeeper = bankkeeper.NewBaseKeeper(
		appCodec, runtime.NewKVStoreService(keys[banktypes.StoreKey]), app.AccountKeeper,
		evmconfig.BlockedAddresses(), authAddr, logger,
	)
	app.BankKeeper = app.BankKeeper.WithObjStoreKey(oKeys[banktypes.ObjectStoreKey])

	skipUpgradeHeights := map[int64]bool{}
	for _, h := range cast.ToIntSlice(appOpts.Get(sdkserver.FlagUnsafeSkipUpgrades)) {
		skipUpgradeHeights[int64(h)] = true
	}
	homePath := cast.ToString(appOpts.Get(flags.FlagHome))
	app.UpgradeKeeper = upgradekeeper.NewKeeper(
		skipUpgradeHeights, runtime.NewKVStoreService(keys[upgradetypes.StoreKey]), appCodec, homePath, app.BaseApp, authAddr,
	)

	app.SysValSetKeeper = sysvalset.NewKeeper(runtime.NewKVStoreService(keys[sysvalset.ModuleName]), app.AccountKeeper, app.BankKeeper)

	app.FeeMarketKeeper = feemarketkeeper.NewKeeper(appCodec, authtypes.NewModuleAddress(govtypes.ModuleName), keys[feemarkettypes.StoreKey])

	tracer := cast.ToString(appOpts.Get(srvflags.EVMTracer))
	app.EVMKeeper = evmkeeper.NewKeeper(
		appCodec, keys[evmtypes.StoreKey], oKeys[evmtypes.ObjectKey], nonTransientKeys,
		authtypes.NewModuleAddress(govtypes.ModuleName),
		app.AccountKeeper,
		app.BankKeeper,
		app.SysValSetKeeper, // stands in for x/staking (ADR-0010)
		app.FeeMarketKeeper,
		&app.ConsensusParamsKeeper,
		noErc20{},
		evmChainID,
		tracer,
	)
	// Nira's pinned EVM fork schedule replaces the library default the keeper just installed.
	if err := evmconfig.SetEVMChainConfig(evmChainID); err != nil {
		panic(err)
	}
	logger.Info("EVM rules", "module", "nira", "fork", evmtypes.GetEthChainConfig().LatestFork(uint64(time.Now().Unix())).String())
	// Standard Ethereum precompiles (ecrecover, sha256, ...). cosmos/evm resolves them through this
	// map: without it any call to 0x01..0x11 panics. Cosmos precompiles stay off (ADR-0010).
	// Plus Nira's ed25519 verify at 0x…0E25 (Q14), activated by genesis params.active_static_precompiles.
	// ponytail: one fixed set (Osaka, on since genesis); pick it by the active fork once a later
	// fork is scheduled at a future time and changes precompiles.
	precompiles := maps.Clone(corevm.PrecompiledContractsOsaka)
	precompiles[ed25519pc.Address] = ed25519pc.Precompile{}
	app.EVMKeeper.WithStaticPrecompiles(precompiles)
	// Observe system-contract events from user txs (logs/metrics only, never reverts a tx).
	app.EVMKeeper.SetHooks(app.SysValSetKeeper)
	app.Explorer = &explorer.Service{
		QueryCtx: app.CreateQueryContext, LastHeight: app.LastBlockHeight,
		EVM: app.EVMKeeper, Bank: app.BankKeeper, SV: app.SysValSetKeeper,
		ChainID: bApp.ChainID(), EVMChainID: evmChainID,
	}
	explorer.SetService(app.Explorer)
	app.EVMKeeper.EnableVirtualFeeCollection()
	app.SysValSetKeeper.SetEVMKeeper(app.EVMKeeper)

	vmModule := vm.NewAppModule(app.EVMKeeper, app.AccountKeeper, app.BankKeeper, app.AccountKeeper.AddressCodec())

	app.ModuleManager = module.NewManager(
		genutil.NewAppModule(app.AccountKeeper, sysvalset.GenutilStaking{}, app, app.txConfig),
		auth.NewAppModule(appCodec, app.AccountKeeper, authsims.RandomGenesisAccounts, nil),
		bank.NewAppModule(appCodec, app.BankKeeper, app.AccountKeeper, nil),
		upgrade.NewAppModule(app.UpgradeKeeper, app.AccountKeeper.AddressCodec()),
		consensus.NewAppModule(appCodec, app.ConsensusParamsKeeper),
		vmModule,
		feemarket.NewAppModule(app.FeeMarketKeeper),
		sysvalset.NewAppModule(app.SysValSetKeeper),
	)

	app.BasicModuleManager = module.NewBasicManagerFromManager(
		app.ModuleManager,
		map[string]module.AppModuleBasic{
			genutiltypes.ModuleName: genutil.NewAppModuleBasic(genutiltypes.DefaultMessageValidator),
		},
	)
	// The CLI `init` reads defaults from BasicModuleManager, so the chain's EVM and fee-market
	// defaults (incl. the EIP-2935 block-hash history preinstall) must live here, not only in
	// app.DefaultGenesis. Without EIP-2935, BLOCKHASH(n) returns 0 for every past block.
	app.BasicModuleManager[evmtypes.ModuleName] = withDefaultGenesis{app.BasicModuleManager[evmtypes.ModuleName], NewEVMGenesisState()}
	app.BasicModuleManager[feemarkettypes.ModuleName] = withDefaultGenesis{app.BasicModuleManager[feemarkettypes.ModuleName], NewFeeMarketGenesisState()}
	app.BasicModuleManager.RegisterLegacyAminoCodec(legacyAmino)
	app.BasicModuleManager.RegisterInterfaces(interfaceRegistry)

	app.ModuleManager.SetOrderPreBlockers(upgradetypes.ModuleName, authtypes.ModuleName, evmtypes.ModuleName)

	app.ModuleManager.SetOrderBeginBlockers(
		feemarkettypes.ModuleName,
		evmtypes.ModuleName,  // after feemarket
		sysvalset.ModuleName, // system calls see this block's EVM context
		authtypes.ModuleName, banktypes.ModuleName, genutiltypes.ModuleName,
		consensusparamtypes.ModuleName, upgradetypes.ModuleName,
	)

	app.ModuleManager.SetOrderEndBlockers(
		banktypes.ModuleName, // credits virtual fee account before sysvalset sweeps it
		authtypes.ModuleName,
		evmtypes.ModuleName,
		sysvalset.ModuleName,      // fee sweep + epoch transition; sole source of validator updates
		feemarkettypes.ModuleName, // last real end blocker: needs full block gas used
		genutiltypes.ModuleName, upgradetypes.ModuleName, consensusparamtypes.ModuleName,
	)

	genesisModuleOrder := []string{
		authtypes.ModuleName, banktypes.ModuleName,
		evmtypes.ModuleName, feemarkettypes.ModuleName,
		sysvalset.ModuleName, // after auth (creates SYSTEM_CALLER account) and vm (contracts exist)
		genutiltypes.ModuleName, upgradetypes.ModuleName, consensusparamtypes.ModuleName,
	}
	app.ModuleManager.SetOrderInitGenesis(genesisModuleOrder...)
	app.ModuleManager.SetOrderExportGenesis(genesisModuleOrder...)

	app.configurator = module.NewConfigurator(app.appCodec, app.MsgServiceRouter(), app.GRPCQueryRouter())
	if err := app.ModuleManager.RegisterServices(app.configurator); err != nil {
		panic(fmt.Sprintf("failed to register services in module manager: %s", err.Error()))
	}

	app.RegisterUpgradeHandlers()

	autocliv1.RegisterQueryServer(app.GRPCQueryRouter(), runtimeservices.NewAutoCLIQueryService(app.ModuleManager.Modules))
	reflectionSvc, err := runtimeservices.NewReflectionService()
	if err != nil {
		panic(err)
	}
	reflectionv1.RegisterReflectionServiceServer(app.GRPCQueryRouter(), reflectionSvc)

	app.MountKVStores(keys)
	app.MountObjectStores(oKeys)

	maxGasWanted := cast.ToUint64(appOpts.Get(srvflags.EVMMaxTxGasWanted))

	app.SetInitChainer(app.InitChainer)
	app.SetPreBlocker(app.PreBlocker)
	app.SetBeginBlocker(app.BeginBlocker)
	app.SetEndBlocker(app.EndBlocker)
	app.SetAnteHandler(newEthOnlyAnteHandler(app.AccountKeeper, app.FeeMarketKeeper, app.EVMKeeper, maxGasWanted, app.onPendingTx))

	if err := app.configureEVMMempool(appOpts, logger); err != nil {
		panic(fmt.Sprintf("failed to configure EVM mempool: %s", err.Error()))
	}

	postHandler, err := posthandler.NewPostHandler(posthandler.HandlerOptions{})
	if err != nil {
		panic(err)
	}
	app.SetPostHandler(postHandler)

	protoFiles, err := proto.MergedRegistry()
	if err != nil {
		panic(err)
	}
	if err := msgservice.ValidateProtoAnnotations(protoFiles); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
	}

	if loadLatest {
		if err := app.LoadLatestVersion(); err != nil {
			logger.Error("error on loading last version", "err", err)
			os.Exit(1)
		}
		ctx := app.NewContextLegacy(true, cmtproto.Header{Height: app.LastBlockHeight(), ChainID: app.ChainID()})
		vmModule.HydrateGlobals(ctx)
	}

	vmrunner.SetRunner(bApp, txnrunner.NewSTMRunner(
		txDecoder,
		nonTransientKeys,
		min(goruntime.GOMAXPROCS(0), goruntime.NumCPU()),
		true,
		func(ms storetypes.MultiStore) string {
			return app.EVMKeeper.GetParams(sdk.NewContext(ms, cmtproto.Header{}, false, log.NewNopLogger())).EvmDenom
		},
	))

	return app
}

func (app *NiraApp) onPendingTx(hash common.Hash) {
	for _, l := range app.pendingTxListeners {
		l(hash)
	}
}

// RegisterPendingTxListener is used by the JSON-RPC server to listen to pending transactions.
func (app *NiraApp) RegisterPendingTxListener(listener func(common.Hash)) {
	app.pendingTxListeners = append(app.pendingTxListeners, listener)
}

func (app *NiraApp) Name() string { return app.BaseApp.Name() }

func (app *NiraApp) BeginBlocker(ctx sdk.Context) (sdk.BeginBlock, error) {
	return app.ModuleManager.BeginBlock(ctx)
}

func (app *NiraApp) EndBlocker(ctx sdk.Context) (sdk.EndBlock, error) {
	return app.ModuleManager.EndBlock(ctx)
}

func (app *NiraApp) Configurator() module.Configurator { return app.configurator }

func (app *NiraApp) InitChainer(ctx sdk.Context, req *abci.RequestInitChain) (*abci.ResponseInitChain, error) {
	var genesisState GenesisState
	if err := json.Unmarshal(req.AppStateBytes, &genesisState); err != nil {
		panic(err)
	}
	if err := app.UpgradeKeeper.SetModuleVersionMap(ctx, app.ModuleManager.GetVersionMap()); err != nil {
		panic(err)
	}
	if h, err := sysvalset.RecoveryStateHash(req.AppStateBytes); err == nil { // halt-recovery restart
		app.SysValSetKeeper.SetRecovery(h, new(big.Int).SetUint64(app.evmChainID))
	}
	return app.ModuleManager.InitGenesis(ctx, app.appCodec, genesisState)
}

func (app *NiraApp) LoadHeight(height int64) error { return app.LoadVersion(height) }

func (app *NiraApp) LegacyAmino() *codec.LegacyAmino               { return app.legacyAmino }
func (app *NiraApp) AppCodec() codec.Codec                         { return app.appCodec }
func (app *NiraApp) InterfaceRegistry() types.InterfaceRegistry    { return app.interfaceRegistry }
func (app *NiraApp) TxConfig() client.TxConfig                     { return app.txConfig }
func (app *NiraApp) GetKey(storeKey string) *storetypes.KVStoreKey { return app.keys[storeKey] }
func (app *NiraApp) GetMempool() sdkmempool.ExtMempool             { return app.EVMMempool }
func (app *NiraApp) GetAnteHandler() sdk.AnteHandler               { return app.AnteHandler() }

func (app *NiraApp) DefaultGenesis() map[string]json.RawMessage {
	return app.BasicModuleManager.DefaultGenesis(app.appCodec)
}

// withDefaultGenesis replaces a module's default genesis; validation stays the module's own.
type withDefaultGenesis struct {
	module.AppModuleBasic
	gen proto.Message
}

func (w withDefaultGenesis) DefaultGenesis(cdc codec.JSONCodec) json.RawMessage {
	return cdc.MustMarshalJSON(w.gen)
}

func (w withDefaultGenesis) ValidateGenesis(cdc codec.JSONCodec, c client.TxEncodingConfig, bz json.RawMessage) error {
	return w.AppModuleBasic.(module.HasGenesisBasics).ValidateGenesis(cdc, c, bz)
}

func (app *NiraApp) RegisterAPIRoutes(apiSvr *api.Server, apiConfig config.APIConfig) {
	clientCtx := apiSvr.ClientCtx
	authtx.RegisterGRPCGatewayRoutes(clientCtx, apiSvr.GRPCGatewayRouter)
	cmtservice.RegisterGRPCGatewayRoutes(clientCtx, apiSvr.GRPCGatewayRouter)
	node.RegisterGRPCGatewayRoutes(clientCtx, apiSvr.GRPCGatewayRouter)
	app.BasicModuleManager.RegisterGRPCGatewayRoutes(clientCtx, apiSvr.GRPCGatewayRouter)
	if err := sdkserver.RegisterSwaggerAPI(apiSvr.ClientCtx, apiSvr.Router, apiConfig.Swagger); err != nil {
		panic(err)
	}
	explorer.RegisterREST(apiSvr.Router, app.Explorer)
}

func (app *NiraApp) RegisterTxService(clientCtx client.Context) {
	authtx.RegisterTxService(app.GRPCQueryRouter(), clientCtx, app.Simulate, app.interfaceRegistry)
}

func (app *NiraApp) RegisterTendermintService(clientCtx client.Context) {
	cmtservice.RegisterTendermintService(clientCtx, app.GRPCQueryRouter(), app.interfaceRegistry, app.Query)
}

func (app *NiraApp) RegisterNodeService(clientCtx client.Context, cfg config.Config) {
	node.RegisterNodeService(clientCtx, app.GRPCQueryRouter(), cfg, func() int64 {
		return app.CommitMultiStore().EarliestVersion()
	})
}

func (app *NiraApp) Close() error {
	var err error
	if m, ok := app.EVMMempool.(*evmmempool.Mempool); ok && m != nil {
		app.Logger().Info("Shutting down mempool")
		err = m.Close()
	}
	err = errors.Join(err, app.BaseApp.Close())
	if err == nil {
		app.Logger().Info("Application gracefully shutdown")
	} else {
		app.Logger().Error("Application shutdown", "error", err)
	}
	return err
}

func (app *NiraApp) AutoCliOpts() autocli.AppOptions {
	modules := make(map[string]appmodule.AppModule)
	for _, m := range app.ModuleManager.Modules {
		if named, ok := m.(module.HasName); ok {
			if am, ok := named.(appmodule.AppModule); ok {
				modules[named.Name()] = am
			}
		}
	}
	return autocli.AppOptions{
		Modules:               modules,
		ModuleOptions:         runtimeservices.ExtractAutoCLIOptions(app.ModuleManager.Modules),
		AddressCodec:          evmaddress.NewEvmCodec(sdk.GetConfig().GetBech32AccountAddrPrefix()),
		ValidatorAddressCodec: evmaddress.NewEvmCodec(sdk.GetConfig().GetBech32ValidatorAddrPrefix()),
		ConsensusAddressCodec: evmaddress.NewEvmCodec(sdk.GetConfig().GetBech32ConsensusAddrPrefix()),
	}
}

// SimulationManager: simulation is not used on this chain.
func (app *NiraApp) SimulationManager() *module.SimulationManager { return nil }
