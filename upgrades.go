package nira

import (
	"fmt"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/tracing"

	sdk "github.com/cosmos/cosmos-sdk/types"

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

// RegisterUpgradeHandlers checks the fork schedule at startup.
func (app *NiraApp) RegisterUpgradeHandlers() {
	if err := validateForks(Forks); err != nil {
		panic(err)
	}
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
