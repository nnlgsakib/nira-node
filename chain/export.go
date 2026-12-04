package nira

import (
	"encoding/json"
	"fmt"

	cmtcrypto "github.com/cometbft/cometbft/crypto/ed25519"
	tmproto "github.com/cometbft/cometbft/proto/tendermint/types"
	cmttypes "github.com/cometbft/cometbft/types"

	servertypes "github.com/cosmos/cosmos-sdk/server/types"
)

// ExportAppStateAndValidators exports state for a genesis file. Validators come from
// x/sysvalset (power 1 each). Zero-height export is not supported: the halt-recovery
// path (docs/spec/finality.md §5) restarts at initial height H+1 instead.
func (app *NiraApp) ExportAppStateAndValidators(forZeroHeight bool, _ []string, modulesToExport []string) (servertypes.ExportedApp, error) {
	if forZeroHeight {
		return servertypes.ExportedApp{}, fmt.Errorf("zero-height export not supported; export at a height")
	}
	ctx := app.NewContextLegacy(true, tmproto.Header{Height: app.LastBlockHeight()})

	genState, err := app.ModuleManager.ExportGenesisForModules(ctx, app.appCodec, modulesToExport)
	if err != nil {
		return servertypes.ExportedApp{}, err
	}
	appState, err := json.MarshalIndent(genState, "", "  ")
	if err != nil {
		return servertypes.ExportedApp{}, err
	}

	set := app.SysValSetKeeper.GetSet(ctx)
	validators := make([]cmttypes.GenesisValidator, len(set))
	for i, m := range set {
		pk := cmtcrypto.PubKey(m.PubKey)
		validators[i] = cmttypes.GenesisValidator{Address: pk.Address(), PubKey: pk, Power: 1, Name: m.Operator}
	}
	return servertypes.ExportedApp{
		AppState:        appState,
		Validators:      validators,
		Height:          app.LastBlockHeight() + 1,
		ConsensusParams: app.GetConsensusParams(ctx),
	}, nil
}
