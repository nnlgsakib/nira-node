package main

import (
	"fmt"
	"os"

	svrcmd "github.com/cosmos/cosmos-sdk/server/cmd"
	sdk "github.com/cosmos/cosmos-sdk/types"
	nira "nira/app"
	"nira/cmd/nirad/cmd"
	"nira/config"
)

func main() {
	setupSDKConfig()

	rootCmd := cmd.NewRootCmd()
	err := svrcmd.Execute(rootCmd, "nirad", config.MustGetDefaultNodeHome())
	if nira.Doppelganger.Load() {
		os.Exit(nira.DoppelgangerExit)
	}
	if err != nil {
		fmt.Fprintln(rootCmd.OutOrStderr(), err)
		os.Exit(1)
	}
}

func setupSDKConfig() {
	cfg := sdk.GetConfig()
	config.SetBech32Prefixes(cfg)
	cfg.Seal()
}
