package duty

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"

	"cosmossdk.io/log/v2"
	"github.com/cometbft/cometbft/p2p"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/spf13/cobra"

	"github.com/cosmos/cosmos-sdk/client"

	evmconfig "nira/config"
	ed25519pc "nira/precompiles/ed25519"
	"nira/sysabi"
)

// Cmd is `nirad duty`: the node's duty key and the operator's registration transaction.
// Duties themselves run inside `nirad start`; nothing else needs to run next to the node.
func Cmd() *cobra.Command {
	cmd := &cobra.Command{Use: "duty", Short: "Validator duty key (duties run inside `nirad start`)"}
	cmd.AddCommand(&cobra.Command{
		Use:   "address",
		Short: "Print this node's duty address (creates <home>/config/duty_key.json if missing)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			home, _ := cmd.Flags().GetString("home")
			k, err := LoadOrCreateKey(KeyFile(home))
			if err != nil {
				return err
			}
			fmt.Println(crypto.PubkeyToAddress(k.PublicKey).Hex())
			return nil
		},
	})
	var operator, dutyFlag, dutyPopFlag, popChainID string
	reg := &cobra.Command{
		Use:   "register-tx",
		Short: "Print the STAKING.register transaction for the operator wallet to sign and send (bond 100,000 NIRA)",
		Long: `Builds register(consPubKey, proofOfPossession, dutyAddress, dutyProof) for this node. The operator
wallet (cold or hardware) sends it; the node never holds operator funds. Both proofs name the
operator, so nobody can register this node's keys under another address. Example:
  cast send <to> <data> --value 100000ether --private-key ... --rpc-url ...`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !common.IsHexAddress(operator) {
				return fmt.Errorf("--operator: not an address")
			}
			home, _ := cmd.Flags().GetString("home")
			cctx, err := client.GetClientQueryContext(cmd)
			if err != nil {
				return err
			}
			evmID, err := evmconfig.EVMChainIDFromChainID(cctx.ChainID)
			if err != nil {
				return err
			}
			cons, err := LoadConsKey(filepath.Join(home, "config", "priv_validator_key.json"))
			if err != nil {
				return err
			}
			op := common.HexToAddress(operator)
			var dutyAddr common.Address
			var dutyPop []byte
			if dutyFlag != "" || dutyPopFlag != "" { // remote signer: the key lives on the signer host
				if !common.IsHexAddress(dutyFlag) {
					return fmt.Errorf("--duty: not an address (nirad duty address on the signer host)")
				}
				dutyAddr = common.HexToAddress(dutyFlag)
				if dutyPop, err = hexutil.Decode(dutyPopFlag); err != nil {
					return fmt.Errorf("--duty-pop: %w (nirad duty pop on the signer host)", err)
				}
				if got, err := dutyOfPoP(dutyPop, new(big.Int).SetUint64(evmID), op); err != nil || got != dutyAddr {
					return fmt.Errorf("--duty-pop: not signed by %s for operator %s on this chain", dutyAddr.Hex(), op.Hex())
				}
			} else {
				k, err := LoadOrCreateKey(KeyFile(home))
				if err != nil {
					return err
				}
				dutyAddr = crypto.PubkeyToAddress(k.PublicKey)
				if dutyPop, err = DutyPoP(k, new(big.Int).SetUint64(evmID), op); err != nil {
					return err
				}
			}
			var pk [32]byte
			copy(pk[:], cons.Public().(ed25519.PublicKey))
			pop := ed25519.Sign(cons, ed25519pc.PoPMessage("REGISTER", evmID, op))
			data, err := sysabi.StakingABI.Pack("register", pk, pop, dutyAddr, dutyPop)
			if err != nil {
				return err
			}
			out, _ := json.MarshalIndent(map[string]string{
				"from": op.Hex(), "to": sysabi.Staking.Hex(), "value": Bond.String(), "data": hexutil.Encode(data),
				"duty_address": dutyAddr.Hex(), "cons_pub_key": hexutil.Encode(pk[:]), "chain_id": cctx.ChainID,
			}, "", "  ")
			fmt.Println(string(out))
			return nil
		},
	}
	reg.Flags().StringVar(&operator, "operator", "", "operator address that will send the transaction (required)")
	_ = reg.MarkFlagRequired("operator")
	reg.Flags().StringVar(&dutyFlag, "duty", "", "duty address from `nirad duty address` on the remote signer host (default: this node's key)")
	reg.Flags().StringVar(&dutyPopFlag, "duty-pop", "", "with --duty: output of `nirad duty pop --operator <operator>` on the signer host")
	popCmd := &cobra.Command{
		Use:   "pop",
		Short: "Print this duty key's proof for an operator: register-tx --duty-pop, or the explorer's duty key change",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !common.IsHexAddress(operator) {
				return fmt.Errorf("--operator: not an address")
			}
			id, err := chainIDOf(popChainID)
			if err != nil {
				return fmt.Errorf("--evm-chain-id: %w", err)
			}
			home, _ := cmd.Flags().GetString("home")
			k, err := LoadOrCreateKey(KeyFile(home))
			if err != nil {
				return err
			}
			sig, err := DutyPoP(k, id, common.HexToAddress(operator))
			if err != nil {
				return err
			}
			fmt.Println(hexutil.Encode(sig))
			return nil
		},
	}
	popCmd.Flags().StringVar(&operator, "operator", "", "operator address the duty key will serve (required)")
	popCmd.Flags().StringVar(&popChainID, "evm-chain-id", "", "EVM chain id (required)")
	_ = popCmd.MarkFlagRequired("operator")
	_ = popCmd.MarkFlagRequired("evm-chain-id")
	cmd.AddCommand(reg, popCmd, signerCmd(), &cobra.Command{
		Use:   "signer-id",
		Short: "Print this signer's p2p ID (creates <home>/config/node_key.json if missing); nodes set it as duty-signer-id",
		RunE: func(cmd *cobra.Command, _ []string) error {
			home, _ := cmd.Flags().GetString("home")
			nk, err := p2p.LoadOrGenNodeKey(filepath.Join(home, "config", "node_key.json"))
			if err != nil {
				return err
			}
			fmt.Println(nk.ID())
			return nil
		},
	})
	return cmd
}

// signerCmd is `nirad duty signer`: a remote signer holding the duty key and its guard (Q17).
func signerCmd() *cobra.Command {
	var listen, allow, chainID string
	c := &cobra.Command{
		Use:   "signer",
		Short: "Run a remote duty signer: holds <home>/config/duty_key.json, serves the listed nodes",
		Long: `Holds the duty key and the attestation guard on a separate host. Each node sets in app.toml:
  [nira]
  duty-signer = "tcp://<signer-host>:26659"
  duty-signer-id = "<output of: nirad duty signer-id --home <signer-home>>"
and the signer allows the nodes' p2p IDs (nirad comet show-node-id on each node). The link is
encrypted and both sides are authenticated. Several nodes may share one signer for failover:
the single guard keeps them from double-attesting.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			home, _ := cmd.Flags().GetString("home")
			id, err := chainIDOf(chainID)
			if err != nil {
				return fmt.Errorf("--evm-chain-id: %w", err)
			}
			ids := map[p2p.ID]bool{}
			for _, s := range strings.Split(allow, ",") {
				if s = strings.TrimSpace(s); s != "" {
					ids[p2p.ID(s)] = true
				}
			}
			if len(ids) == 0 {
				return fmt.Errorf("--allow: at least one node ID")
			}
			nk, err := p2p.LoadOrGenNodeKey(filepath.Join(home, "config", "node_key.json"))
			if err != nil {
				return err
			}
			k, err := LoadOrCreateKey(KeyFile(home))
			if err != nil {
				return err
			}
			g, err := LoadGuard(GuardFile(home))
			if err != nil {
				return err
			}
			ln, err := net.Listen("tcp", strings.TrimPrefix(listen, "tcp://"))
			if err != nil {
				return err
			}
			logger := log.NewLogger(os.Stderr)
			s := &LocalSigner{Key: k, ChainID: id, Guard: g}
			logger.Info("duty signer listening", "addr", ln.Addr(), "signer_id", nk.ID(), "duty_address", s.Address(), "evm_chain_id", id)
			return Serve(ln, nk.PrivKey, ids, s, logger)
		},
	}
	c.Flags().StringVar(&listen, "listen", "tcp://0.0.0.0:26659", "listen address")
	c.Flags().StringVar(&allow, "allow", "", "comma-separated p2p IDs of the nodes allowed to connect (required)")
	c.Flags().StringVar(&chainID, "evm-chain-id", "", "EVM chain id this signer signs for (required)")
	_ = c.MarkFlagRequired("evm-chain-id")
	return c
}

// LoadConsKey reads the ed25519 private key from a CometBFT priv_validator_key.json.
func LoadConsKey(path string) (ed25519.PrivateKey, error) {
	var f struct {
		PrivKey struct {
			Value string `json:"value"`
		} `json:"priv_key"`
	}
	bz, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(bz, &f)
	}
	if err != nil {
		return nil, fmt.Errorf("priv_validator_key: %w", err)
	}
	k, err := base64.StdEncoding.DecodeString(f.PrivKey.Value)
	if err != nil || len(k) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("priv_validator_key: not an ed25519 key")
	}
	return ed25519.PrivateKey(k), nil
}
