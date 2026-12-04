package duty

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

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
	var operator string
	reg := &cobra.Command{
		Use:   "register-tx",
		Short: "Print the STAKING.register transaction for the operator wallet to sign and send (bond 100,000 NIRA)",
		Long: `Builds register(consPubKey, proofOfPossession, dutyAddress) for this node. The operator wallet
(cold or hardware) sends it; the node never holds operator funds. Example:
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
			k, err := LoadOrCreateKey(KeyFile(home))
			if err != nil {
				return err
			}
			op := common.HexToAddress(operator)
			var pk [32]byte
			copy(pk[:], cons.Public().(ed25519.PublicKey))
			pop := ed25519.Sign(cons, ed25519pc.PoPMessage("REGISTER", evmID, op))
			dutyAddr := crypto.PubkeyToAddress(k.PublicKey)
			data, err := sysabi.StakingABI.Pack("register", pk, pop, dutyAddr)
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
	cmd.AddCommand(reg)
	return cmd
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
