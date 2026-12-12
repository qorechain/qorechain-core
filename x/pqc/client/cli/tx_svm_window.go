package cli

import (
	"bytes"
	"crypto/ed25519"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	sdkmath "cosmossdk.io/math"

	"github.com/spf13/cobra"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/client/tx"

	"github.com/qorechain/qorechain-core/x/pqc/types"
	svmtypes "github.com/qorechain/qorechain-core/x/svm/types"
)

const (
	flagAllowedPrograms  = "allowed-programs"
	flagSVMKeypair       = "svm-keypair"
	flagSVMKeyProof      = "svm-key-proof"
	flagSVMKeyNonce      = "svm-key-nonce"
	flagOnBehalfMaxTxs   = "on-behalf-max-txs"
	flagBridgeMaxTxs     = "bridge-max-txs"
	flagBridgeMaxValue   = "bridge-max-value"
	flagOnBehalfMaxValue = "on-behalf-max-value"
)

// readSolanaKeypair reads a solana-cli keypair file: a JSON array of the 64
// bytes of an ed25519 private key (seed, then public key).
func readSolanaKeypair(path string) (ed25519.PrivateKey, error) {
	bz, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw []int
	if err := json.Unmarshal(bz, &raw); err != nil {
		return nil, fmt.Errorf("%s is not a solana-cli keypair file (JSON array of 64 bytes): %w", path, err)
	}
	if len(raw) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("%s holds %d bytes, want %d", path, len(raw), ed25519.PrivateKeySize)
	}
	key := make([]byte, ed25519.PrivateKeySize)
	for i, b := range raw {
		if b < 0 || b > 255 {
			return nil, fmt.Errorf("%s: byte %d out of range", path, i)
		}
		key[i] = byte(b)
	}
	priv := ed25519.NewKeyFromSeed(key[:ed25519.SeedSize])
	if !bytes.Equal(priv, key) {
		return nil, fmt.Errorf("%s: the public half does not match the seed", path)
	}
	return priv, nil
}

// svmWindowKeyProof returns the proof that the opener holds the window key
// (pqc-svm-window-key-proof): signed here with --svm-keypair, or given ready
// made (base58 or hex) with --svm-key-proof, e.g. from a wallet's off-chain
// message signing of SVMWindowKeyProofSignBytes.
func svmWindowKeyProof(cmd *cobra.Command, chainID, sender string, pk [32]byte, nonce uint64) ([]byte, error) {
	path, _ := cmd.Flags().GetString(flagSVMKeypair)
	given, _ := cmd.Flags().GetString(flagSVMKeyProof)
	msg := types.SVMWindowKeyProofSignBytes(chainID, sender, pk, nonce)
	var proof []byte
	switch {
	case path != "" && given != "":
		return nil, fmt.Errorf("give --%s or --%s, not both", flagSVMKeypair, flagSVMKeyProof)
	case path != "":
		priv, err := readSolanaKeypair(path)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(priv.Public().(ed25519.PublicKey), pk[:]) {
			return nil, fmt.Errorf("--%s holds the key %s, not %s", flagSVMKeypair,
				svmtypes.Base58Encode([32]byte(priv.Public().(ed25519.PublicKey))), svmtypes.Base58Encode(pk))
		}
		proof = ed25519.Sign(priv, msg)
	case given != "":
		if b, err := hex.DecodeString(strings.TrimPrefix(given, "0x")); err == nil && len(b) == ed25519.SignatureSize {
			proof = b
		} else if b, err := svmtypes.Base58DecodeBytes(given, ed25519.SignatureSize); err == nil && len(b) == ed25519.SignatureSize {
			proof = b
		} else {
			return nil, fmt.Errorf("--%s must be a 64-byte ed25519 signature, hex or base58", flagSVMKeyProof)
		}
	default:
		return nil, fmt.Errorf("the window needs the proof that you hold the Solana key: --%s <solana-cli keypair file>, "+
			"or --%s <signature of %q by that key>", flagSVMKeypair, flagSVMKeyProof, msg)
	}
	if !ed25519.Verify(ed25519.PublicKey(pk[:]), msg, proof) {
		return nil, fmt.Errorf("the key proof does not verify for %s, sender %s, chain %s", svmtypes.Base58Encode(pk), sender, chainID)
	}
	return proof, nil
}

// GetCmdOpenSVMWindow returns the command that authorises one Solana
// (ed25519) key to sign Solana-format transactions for the sender's account,
// for a bounded period (v3.2.9).
func GetCmdOpenSVMWindow() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "open-svm-window [solana-pubkey-base58] [blocks] [max-txs] [max-value]",
		Short: "Authorise a Solana wallet key for your account, bounded in blocks, transactions and value",
		Long: `Open a post-quantum authorisation window for the SVM lane.

Inside the window, Solana transactions signed by the named ed25519 key (a
Phantom, Solflare or solana-cli keypair) act for your account: wherever the
transaction names the key, the chain uses your account, and the key is its
signer. Outside it the key is only a Solana account of its own and cannot touch
yours. Like every Cosmos-lane message this needs your post-quantum signature.

  solana-pubkey  the wallet's address (base58)
  blocks         how long the window stays open
  max-txs        how many Solana transactions it admits
  max-value      the total your native balance may lose through them, fees
                 included (uqor or qor, e.g. 25qor)

Known limits: token amounts are not counted in max-value (it counts native
QOR only). With the default scope (no --allowed-programs) the key can transfer
and burn your SPL tokens for the fee alone; it cannot approve a delegate, change
a token account's owner or close authority, or change a mint or freeze
authority (those need your own signature, or --allowed-programs naming the
token program, and such grants then outlive the window). To exclude token
actions, pass --allowed-programs without the token program: the programs every
instruction of an admitted transaction must call.

The window needs the proof that you hold the Solana key (a public key is
public): --svm-keypair <file> signs it with a solana-cli keypair, or
--svm-key-proof takes the signature a wallet made of the text
"qorechain-svm-window-key-v1|<chain-id>|<your address>|<solana-pubkey>", followed
by "|<n>" when the key's proofs have already opened n > 0 windows (the command
reads n from the chain, or takes --svm-key-nonce), so a proof opens one window.

Authz grants: a MsgExecuteProgram another account sends in your name under an
authz grant (a person or a contract you granted MsgExecuteProgram) acts only
within this window's scope and its own budget, --on-behalf-max-txs and
--on-behalf-max-value, separate from the key's max-txs and max-value. With no
on-behalf budget (the default) such grants are refused. The on-behalf value
bound counts native QOR leaving every account the execution touches, the
lamports of a MsgCreateAccount, the rent of a MsgDeployProgram and the SVM flat
fee each nested message makes you pay (1,400 uqor at default parameters), so
--on-behalf-max-value must be at least --on-behalf-max-txs x the flat fee plus
what the executions move; a token account may change only when
--allowed-programs names the token program.

A key rotation or migration of your post-quantum key ends the window. Close it
early with close-svm-window.`,
		Example: `  qorechaind tx pqc open-svm-window 7xKX...base58 3600 10 25qor --svm-keypair ~/.config/solana/id.json --from me --chain-id <id> --generate-only > w.json
  qorechaind tx pqc cosign w.json --from me --pqc-key me-mldsa --chain-id <id>`,
		Args: cobra.RangeArgs(1, 4),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			pk, err := svmtypes.Base58DecodeCanonical(args[0])
			if err != nil {
				return fmt.Errorf("solana-pubkey: %w", err)
			}
			args = append(args[1:], defaultEVMWindowArgs[len(args)-1:]...)
			blocks, err := strconv.ParseUint(args[0], 10, 64)
			if err != nil {
				return fmt.Errorf("blocks: %w", err)
			}
			maxTxs, err := strconv.ParseUint(args[1], 10, 64)
			if err != nil {
				return fmt.Errorf("max-txs: %w", err)
			}
			maxValue, err := parseValueUqor(args[2])
			if err != nil {
				return fmt.Errorf("max-value: %w", err)
			}
			programs, err := cmd.Flags().GetStringSlice(flagAllowedPrograms)
			if err != nil {
				return err
			}
			if clientCtx.ChainID == "" {
				return fmt.Errorf("--%s is needed: the key proof names the chain", flags.FlagChainID)
			}
			nonce, err := svmWindowKeyNonce(cmd, clientCtx, pk)
			if err != nil {
				return err
			}
			proof, err := svmWindowKeyProof(cmd, clientCtx.ChainID, clientCtx.GetFromAddress().String(), pk, nonce)
			if err != nil {
				return err
			}
			obTxs, err := cmd.Flags().GetUint64(flagOnBehalfMaxTxs)
			if err != nil {
				return err
			}
			// Left unset (nil) when not given, so the message encodes as
			// before the on-behalf budget existed.
			var obValue *sdkmath.Int
			if v, _ := cmd.Flags().GetString(flagOnBehalfMaxValue); v != "" {
				parsed, err := parseValueUqor(v)
				if err != nil {
					return fmt.Errorf("on-behalf-max-value: %w", err)
				}
				obValue = &parsed
			}
			brTxs, err := cmd.Flags().GetUint64(flagBridgeMaxTxs)
			if err != nil {
				return err
			}
			var brValue *sdkmath.Int
			if v, _ := cmd.Flags().GetString(flagBridgeMaxValue); v != "" {
				parsed, err := parseValueUqor(v)
				if err != nil {
					return fmt.Errorf("bridge-max-value: %w", err)
				}
				brValue = &parsed
			}
			msg := &types.MsgOpenSVMWindow{
				BridgeMaxTxs:     brTxs,
				BridgeMaxValue:   brValue,
				SVMKeyProof:      proof,
				OnBehalfMaxTxs:   obTxs,
				OnBehalfMaxValue: obValue,
				Sender:           clientCtx.GetFromAddress().String(),
				SVMPubkey:        pk[:],
				Blocks:           blocks,
				MaxTxs:           maxTxs,
				MaxValue:         maxValue,
				AllowedPrograms:  programs,
			}
			if err := msg.Validate(); err != nil {
				return err
			}
			return tx.GenerateOrBroadcastTxCLI(clientCtx, cmd.Flags(), msg)
		},
	}
	cmd.Flags().StringSlice(flagAllowedPrograms, nil, "admit only transactions whose every instruction calls one of these programs (base58)")
	cmd.Flags().String(flagSVMKeypair, "", "solana-cli keypair file of the window key; signs the proof that you hold it")
	cmd.Flags().String(flagSVMKeyProof, "", "the proof made elsewhere: the key's ed25519 signature (hex or base58) of the text this command prints without it")
	cmd.Flags().Int64(flagSVMKeyNonce, -1, "how many windows the key's proofs have opened (the proof signs it); -1 = read it from the chain")
	cmd.Flags().Uint64(flagOnBehalfMaxTxs, 0, "how many MsgExecuteProgram sent in your name under an authz grant the window admits (0: none)")
	cmd.Flags().String(flagOnBehalfMaxValue, "", "native value those executions may move in total (uqor, or e.g. 5qor); separate from max-value")
	cmd.Flags().Uint64(flagBridgeMaxTxs, 0, "how many SVM calls through the EVM bridge 0x0901 the window admits for you: calls by your EVM (classical) key or your EIP-7702 code, which anyone can invoke (0: none; v3.2.10)")
	cmd.Flags().String(flagBridgeMaxValue, "", "native value those bridge calls may move in total (uqor, or e.g. 5qor); separate from max-value and the on-behalf budget")
	flags.AddTxFlagsToCmd(cmd)
	return cmd
}

// GetCmdCloseSVMWindow returns the command that revokes the SVM window.
func GetCmdCloseSVMWindow() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "close-svm-window",
		Short: "Revoke your SVM-lane authorisation window immediately",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			msg := &types.MsgCloseSVMWindow{Sender: clientCtx.GetFromAddress().String()}
			return tx.GenerateOrBroadcastTxCLI(clientCtx, cmd.Flags(), msg)
		},
	}
	flags.AddTxFlagsToCmd(cmd)
	return cmd
}

// svmWindowKeyNonce is the count the key's next proof signs: --svm-key-nonce,
// or read from the chain (pqc store, types.SVMWindowKeyNonceKey).
func svmWindowKeyNonce(cmd *cobra.Command, clientCtx client.Context, pk [32]byte) (uint64, error) {
	if n, _ := cmd.Flags().GetInt64(flagSVMKeyNonce); n >= 0 {
		return uint64(n), nil
	}
	// The query (Query/SVMWindowKeyProof); the raw store read for a
	// node without it.
	if res, err := types.NewQueryClient(clientCtx).SVMWindowKeyProof(cmd.Context(),
		&types.QuerySVMWindowKeyProofRequest{SvmPubkey: svmtypes.Base58Encode(pk)}); err == nil {
		return res.Nonce, nil
	}
	bz, _, err := clientCtx.QueryStore(types.SVMWindowKeyNonceKey(pk), types.StoreKey)
	if err != nil {
		return 0, fmt.Errorf("reading the key proof nonce of %s from the chain: %w (give --%s)",
			svmtypes.Base58Encode(pk), err, flagSVMKeyNonce)
	}
	if len(bz) != 8 {
		return 0, nil
	}
	return binary.BigEndian.Uint64(bz), nil
}
