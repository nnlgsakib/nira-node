package sysvalset

import (
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"time"

	dbm "github.com/cometbft/cometbft-db"
	"github.com/cometbft/cometbft/store"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/spf13/cobra"

	sdkserver "github.com/cosmos/cosmos-sdk/server"

	evmconfig "nira/config"
	"nira/duty"
)

// RecoveryCmd is `nirad recovery`: the halt-recovery restart (docs/spec/finality.md §5).
//
//  1. stop the node; nirad export > exported.json            (state at the halt height H)
//  2. nirad recovery prepare exported.json --halt-height H   (initial height H+2, empty validators)
//  3. every operator: nirad recovery hash recovery.json      (compare with their own prepare)
//  4. every validator node: nirad recovery sign recovery.json
//  5. coordinator: nirad recovery add-signatures recovery.json <sig>...
//  6. everyone: reset data, install recovery.json as genesis.json, nirad start
//
// Every node checks the signatures at InitChain; a file without more than 2/3 of the Active
// pool does not start.
func RecoveryCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "recovery", Short: "Halt recovery: restart from exported state with a committee of signers"}

	var height int64
	var out string
	prepare := &cobra.Command{
		Use:   "prepare <exported-genesis.json>",
		Short: "Turn `nirad export` output into a recovery genesis (initial height H+2, no signatures yet)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if out == "" {
				out = args[0]
			}
			cfg := sdkserver.GetServerContextFromCmd(cmd).Config // this (stopped) node's block store
			t, hash, err := HaltBlock(cfg.DBDir(), cfg.DBBackend, height)
			if err != nil {
				return err
			}
			if err := PrepareRecovery(args[0], out, height, t, hash); err != nil {
				return err
			}
			return printHash(out)
		},
	}
	prepare.Flags().Int64Var(&height, "halt-height", 0, "last committed height of the halted chain")
	prepare.Flags().StringVarP(&out, "output", "o", "", "output file (default: overwrite input)")

	cmd.AddCommand(prepare, &cobra.Command{
		Use:   "hash <recovery-genesis.json>",
		Short: "Print the state hash and the digest validators sign (compare across operators)",
		Args:  cobra.ExactArgs(1),
		RunE:  func(_ *cobra.Command, args []string) error { return printHash(args[0]) },
	}, &cobra.Command{
		Use:   "sign <recovery-genesis.json>",
		Short: "Sign the recovery digest with this node's duty key",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			home, _ := cmd.Flags().GetString("home")
			path := duty.KeyFile(home)
			if _, err := os.Stat(path); err != nil {
				return fmt.Errorf("duty key %s: %w", path, err)
			}
			k, err := duty.LoadOrCreateKey(path)
			if err != nil {
				return err
			}
			_, digest, err := recoveryDigest(args[0])
			if err != nil {
				return err
			}
			sig, err := crypto.Sign(digest[:], k)
			if err != nil {
				return err
			}
			return printJSON(map[string]string{"duty_address": crypto.PubkeyToAddress(k.PublicKey).Hex(), "signature": hexutil.Encode(sig)})
		},
	}, &cobra.Command{
		Use:   "add-signatures <recovery-genesis.json> <signature>...",
		Short: "Add validator signatures to the recovery genesis (duplicates ignored)",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			n, err := AddRecoverySignatures(args[0], args[1:])
			if err != nil {
				return err
			}
			fmt.Printf("%d signatures; the node checks them against the Active pool at start\n", n)
			return nil
		},
	}, &cobra.Command{
		Use:   "unlock",
		Short: "Leave automatic recovery: restore the consensus-key state and drop this node's recovery files",
		Long: `Use only when the operators agree that the halted chain continues and the recovery is abandoned.
This node's recovery vote may already be with other nodes; restarting the halted chain while a
recovery can still reach its quorum risks two chains.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			home, _ := cmd.Flags().GetString("home")
			return UnlockRecovery(home, filepath.Join(home, "data", "priv_validator_state.json"))
		},
	})
	return cmd
}

// PrepareRecovery turns `nirad export` output (state at the last committed height H) into a
// recovery genesis without signatures: initial height H+2, no genesis validators.
func PrepareRecovery(in, out string, height int64, haltTime time.Time, haltHash []byte) error {
	if height < 1 {
		return fmt.Errorf("--halt-height: last committed height required")
	}
	g, gs, err := readGenesis(in)
	if err != nil {
		return err
	}
	gs.Recovery = &Recovery{HaltHeight: height, HaltTime: haltTime.UTC(), HaltBlockHash: haltHash, Signatures: []string{}}
	if err := gs.Validate(); err != nil {
		return err
	}
	// the halted chain's genesis_time would make the first block older than the halt: time must not go back
	g["genesis_time"] = mustJSON(gs.Recovery.GenesisTime().Format(time.RFC3339Nano))
	// H+1 was never committed but may hold votes from the halted rounds: skip it, so no
	// validator can double-sign at a height it already voted on.
	g["initial_height"] = mustJSON(strconv.FormatInt(height+2, 10))
	if err := emptyValidators(g); err != nil { // the app returns the recovered committee
		return err
	}
	return writeGenesis(out, g, gs)
}

// HaltBlock reads the time and hash of committed block h from a stopped node's CometBFT block
// store (dataDir, db_backend). Every honest node holds the same block h.
func HaltBlock(dataDir, backend string, h int64) (time.Time, []byte, error) {
	db, err := dbm.NewDB("blockstore", dbm.BackendType(backend), dataDir)
	if err != nil {
		return time.Time{}, nil, fmt.Errorf("block store: %w", err)
	}
	defer db.Close()
	m := store.NewBlockStore(db).LoadBlockMeta(h)
	if m == nil {
		return time.Time{}, nil, fmt.Errorf("block %d is not in this node's block store (run prepare on a node that has it)", h)
	}
	return m.Header.Time, m.BlockID.Hash, nil
}

// AddRecoverySignatures adds signatures over the file's recovery digest (duplicates ignored)
// and returns how many the file holds.
func AddRecoverySignatures(path string, sigs []string) (int, error) {
	_, digest, err := recoveryDigest(path)
	if err != nil {
		return 0, err
	}
	g, gs, err := readGenesis(path)
	if err != nil {
		return 0, err
	}
	have := map[string]bool{}
	for _, s := range gs.Recovery.Signatures {
		have[s] = true
	}
	for _, s := range sigs {
		sig, err := hexutil.Decode(s)
		if err != nil || len(sig) != 65 {
			return 0, fmt.Errorf("%s: not a 65-byte hex signature", s)
		}
		if _, err := crypto.SigToPub(digest[:], sig); err != nil {
			return 0, fmt.Errorf("%s: %w", s, err)
		}
		if !have[s] {
			gs.Recovery.Signatures = append(gs.Recovery.Signatures, s)
			have[s] = true
		}
	}
	return len(gs.Recovery.Signatures), writeGenesis(path, g, gs)
}

// RecoveryStateHashOf is the state hash of a recovery genesis file (what validators sign).
func RecoveryStateHashOf(path string) ([32]byte, error) {
	g, _, err := readGenesis(path)
	if err != nil {
		return [32]byte{}, err
	}
	return RecoveryStateHash(g["app_state"])
}

// emptyValidators clears the CometBFT genesis validators: consensus.validators (SDK v0.50+
// AppGenesis) or the legacy top-level validators.
func emptyValidators(g map[string]json.RawMessage) error {
	if c, ok := g["consensus"]; ok {
		var cons map[string]json.RawMessage
		if err := json.Unmarshal(c, &cons); err != nil {
			return fmt.Errorf("consensus: %w", err)
		}
		cons["validators"] = json.RawMessage("[]")
		g["consensus"] = mustJSON(cons)
		return nil
	}
	g["validators"] = json.RawMessage("[]")
	return nil
}

func readGenesis(path string) (map[string]json.RawMessage, *GenesisState, error) {
	bz, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var g map[string]json.RawMessage
	if err := json.Unmarshal(bz, &g); err != nil {
		return nil, nil, err
	}
	var app map[string]json.RawMessage
	if err := json.Unmarshal(g["app_state"], &app); err != nil {
		return nil, nil, fmt.Errorf("app_state: %w", err)
	}
	var gs GenesisState
	if err := json.Unmarshal(app[ModuleName], &gs); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", ModuleName, err)
	}
	return g, &gs, nil
}

func writeGenesis(path string, g map[string]json.RawMessage, gs *GenesisState) error {
	var app map[string]json.RawMessage
	if err := json.Unmarshal(g["app_state"], &app); err != nil {
		return err
	}
	app[ModuleName] = mustJSON(gs)
	g["app_state"] = mustJSON(app)
	bz, err := json.MarshalIndent(g, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, bz, 0o644)
}

func recoveryDigest(path string) (*GenesisState, [32]byte, error) {
	g, gs, err := readGenesis(path)
	if err != nil {
		return nil, [32]byte{}, err
	}
	if gs.Recovery == nil {
		return nil, [32]byte{}, fmt.Errorf("%s: not a recovery genesis (run prepare)", path)
	}
	var chainID string
	if err := json.Unmarshal(g["chain_id"], &chainID); err != nil {
		return nil, [32]byte{}, err
	}
	evmID, err := evmconfig.EVMChainIDFromChainID(chainID)
	if err != nil {
		return nil, [32]byte{}, err
	}
	h, err := RecoveryStateHash(g["app_state"])
	if err != nil {
		return nil, [32]byte{}, err
	}
	return gs, RecoveryDigest(new(big.Int).SetUint64(evmID), gs.Recovery.HaltHeight, h), nil
}

func printHash(path string) error {
	g, _, err := readGenesis(path)
	if err != nil {
		return err
	}
	gs, digest, err := recoveryDigest(path)
	if err != nil {
		return err
	}
	h, _ := RecoveryStateHash(g["app_state"])
	return printJSON(map[string]any{"halt_height": gs.Recovery.HaltHeight, "state_hash": hexutil.Encode(h[:]),
		"digest": hexutil.Encode(digest[:]), "signatures": len(gs.Recovery.Signatures)})
}

func printJSON(v any) error {
	bz, err := json.MarshalIndent(v, "", "  ")
	if err == nil {
		fmt.Println(string(bz))
	}
	return err
}
