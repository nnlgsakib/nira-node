package app

import (
	"context"
	"fmt"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/tracing"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"

	"github.com/cosmos/evm/x/vm/statedb"
)

// Fork is a coordinated chain upgrade compiled into the binary, scheduled by height, like an
// Ethereum hard fork: there is no on-chain governance and no admin key (ADR-0005, ADR-0014).
// Apply runs once, in the PreBlocker of Height, before any transaction of that block; an error
// halts the node rather than let it diverge. Runbook: docs/operations/upgrades.md.
type Fork struct {
	Name   string
	Height int64
	Apply  func(ctx sdk.Context, app *NiraApp) error
}

// Forks of this binary, ascending by height. Released forks stay listed forever: a node syncing
// from genesis must replay them at the same heights.
var Forks = []Fork{}

// Upgrade is a binary switch announced on chain, for changes a Fork cannot gate by height (a
// dependency update): a Fork in an earlier release writes the plan (SchedulePlan), so at the
// plan height every node halts by itself with `UPGRADE "<name>" NEEDED` and writes
// data/upgrade-info.json (Cosmovisor swaps the binary on it), unless its binary lists the
// upgrade here. Then this binary runs Migrate once, at the plan height, plus module migrations.
// Stores adds/removes module stores at that height. Listed forever, like Forks: x/upgrade
// refuses to run a binary that lacks the handler of the last applied plan.
type Upgrade struct {
	Name    string
	Stores  storetypes.StoreUpgrades
	Migrate func(ctx sdk.Context, app *NiraApp) error // nil: module migrations only
}

// Upgrades this binary can apply (see Upgrade). Runbook: docs/operations/upgrades.md.
var Upgrades = []Upgrade{}

// SchedulePlan is a Fork's Apply that announces Upgrade `name` at `height` on chain. info is
// shown in the halt message and read by Cosmovisor: JSON
// {"binaries":{"linux/amd64":"<url>?checksum=sha256:<hex>"}} lets it download the binary.
func SchedulePlan(name string, height int64, info string) func(sdk.Context, *NiraApp) error {
	return func(ctx sdk.Context, app *NiraApp) error {
		return app.UpgradeKeeper.ScheduleUpgrade(ctx, upgradetypes.Plan{Name: name, Height: height, Info: info})
	}
}

// RegisterUpgradeHandlers checks the fork schedule and registers the upgrades at startup.
func (app *NiraApp) RegisterUpgradeHandlers() {
	if err := validateForks(Forks); err != nil {
		panic(err)
	}
	if err := validateUpgrades(Upgrades); err != nil {
		panic(err)
	}
	for _, u := range Upgrades {
		app.UpgradeKeeper.SetUpgradeHandler(u.Name, func(ctx context.Context, _ upgradetypes.Plan, vm module.VersionMap) (module.VersionMap, error) {
			if u.Migrate != nil {
				if err := u.Migrate(sdk.UnwrapSDKContext(ctx), app); err != nil {
					return nil, err
				}
			}
			return app.ModuleManager.RunMigrations(ctx, app.configurator, vm)
		})
	}
	// Store changes apply when this binary first starts at the plan height: the old binary wrote
	// upgrade-info.json when it halted there.
	info, err := app.UpgradeKeeper.ReadUpgradeInfoFromDisk()
	if err != nil || info.Name == "" || app.UpgradeKeeper.IsSkipHeight(info.Height) {
		return
	}
	for _, u := range Upgrades {
		if u.Name == info.Name {
			app.SetStoreLoader(upgradetypes.UpgradeStoreLoader(info.Height, &u.Stores))
		}
	}
}

func validateUpgrades(us []Upgrade) error {
	names := map[string]bool{}
	for i, u := range us {
		if u.Name == "" || names[u.Name] {
			return fmt.Errorf("upgrade %d %q: needs a unique name", i, u.Name)
		}
		names[u.Name] = true
	}
	return nil
}

func validateForks(fs []Fork) error {
	names := map[string]bool{}
	for i, f := range fs {
		if f.Name == "" || names[f.Name] || f.Height < 2 || f.Apply == nil {
			return fmt.Errorf("fork %d %q: needs a unique name, height >= 2 and Apply", i, f.Name)
		}
		if i > 0 && f.Height <= fs[i-1].Height {
			return fmt.Errorf("fork %q: heights must be strictly ascending", f.Name)
		}
		names[f.Name] = true
	}
	return nil
}

// applyForks runs the fork scheduled for this block, if any.
func (app *NiraApp) applyForks(ctx sdk.Context) {
	for _, f := range Forks {
		if f.Height == ctx.BlockHeight() {
			if err := f.Apply(ctx, app); err != nil {
				panic(fmt.Errorf("fork %s at height %d: %w", f.Name, f.Height, err))
			}
			ctx.Logger().Info("fork applied", "module", "nira", "fork", f.Name, "height", f.Height)
		}
	}
}

// SetSystemCode replaces a system contract's runtime code, keeping its storage: the way a fork
// ships new contract logic (storage layout must stay compatible, or the fork migrates it).
func (app *NiraApp) SetSystemCode(ctx sdk.Context, addr common.Address, code []byte) error {
	db := statedb.New(ctx, app.EVMKeeper, statedb.NewEmptyTxConfig())
	db.SetCode(addr, code, tracing.CodeChangeUnspecified)
	return db.Commit()
}
