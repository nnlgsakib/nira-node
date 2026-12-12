package app

import (
	"testing"

	"cosmossdk.io/log/v2"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

func TestForks(t *testing.T) {
	ok := func(sdk.Context, *NiraApp) error { return nil }
	for _, bad := range [][]Fork{
		{{Name: "a", Height: 10, Apply: ok}, {Name: "a", Height: 20, Apply: ok}}, // duplicate name
		{{Name: "a", Height: 20, Apply: ok}, {Name: "b", Height: 20, Apply: ok}}, // not ascending
		{{Name: "a", Height: 1, Apply: ok}},                                      // genesis height
		{{Name: "a", Height: 10}},                                                // no Apply
	} {
		if validateForks(bad) == nil {
			t.Fatalf("invalid schedule accepted: %+v", bad)
		}
	}
	ran := map[int64]int{}
	saved := Forks
	defer func() { Forks = saved }()
	Forks = []Fork{{Name: "x", Height: 5, Apply: func(ctx sdk.Context, _ *NiraApp) error { ran[ctx.BlockHeight()]++; return nil }}}
	if err := validateForks(Forks); err != nil {
		t.Fatal(err)
	}
	app := &NiraApp{}
	for h := int64(1); h <= 8; h++ {
		app.applyForks(sdk.Context{}.WithBlockHeight(h).WithLogger(log.NewNopLogger()))
	}
	if len(ran) != 1 || ran[5] != 1 {
		t.Fatalf("fork must run exactly once at its height, ran %v", ran)
	}
}

func TestUpgrades(t *testing.T) {
	for _, bad := range [][]Upgrade{{{Name: ""}}, {{Name: "a"}, {Name: "a"}}} {
		if validateUpgrades(bad) == nil {
			t.Fatalf("invalid upgrades accepted: %+v", bad)
		}
	}
	if err := validateUpgrades([]Upgrade{{Name: "a"}, {Name: "b"}}); err != nil {
		t.Fatal(err)
	}
}
