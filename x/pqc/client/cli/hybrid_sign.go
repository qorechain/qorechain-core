package cli

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/crypto/keyring"
	cryptotypes "github.com/cosmos/cosmos-sdk/crypto/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	txtypes "github.com/cosmos/cosmos-sdk/types/tx"
	signing "github.com/cosmos/cosmos-sdk/types/tx/signing"
	authsigning "github.com/cosmos/cosmos-sdk/x/auth/signing"
	authtxconfig "github.com/cosmos/cosmos-sdk/x/auth/tx/config"

	txsigning "cosmossdk.io/x/tx/signing"
	"cosmossdk.io/x/tx/signing/textual"
	upgradetypes "cosmossdk.io/x/upgrade/types"

	bip39 "github.com/cosmos/go-bip39"
	qpqc "github.com/qorechain/qorechain-pqc/go"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// pqcSignerCommands returns the full-build PQC client-signer commands
// (gen-key, cosign). These require the FFI library and so are only present in
// the full (validator) build; the community build provides stubs.
func pqcSignerCommands() []*cobra.Command {
	return append([]*cobra.Command{getCmdGenPQCKey(), getCmdCosign(), getCmdRecoverPQCKey(), getCmdRotatePQCKey()},
		multisigCommands()...)
}

// deriveDilithiumSeed returns the FIPS-204 seed for a derivation name. "adapter"
// (SDK / @qorechain/wallet-adapter, address-bound) is the canonical ecosystem
// derivation; "bridge" (@qorechain/chain-bridge, faucet-api / dashboard backends)
// is the legacy mnemonic-only derivation. See [[chain-pqc-standards-migration]].
//
// Neither derivation takes the BIP-39 passphrase: the words alone reproduce the
// post-quantum key.
//
// Both inputs are put in their canonical form first, the form the SDK and the
// wallet adapter derive from: the address as the lower-case bech32 string of
// its bytes (an upper-case or otherwise re-encoded spelling of the same
// account derives the same key), and the mnemonic as valid BIP-39 words in
// lower case separated by single spaces. A canonical input derives exactly
// what it always did; an address that is not bech32 or a phrase that is not
// a valid BIP-39 mnemonic is refused instead of silently deriving a key
// nobody can reproduce.
func deriveDilithiumSeed(derivation, address, mnemonic string) ([]byte, error) {
	words, err := canonicalMnemonic(mnemonic)
	if err != nil {
		return nil, err
	}
	switch derivation {
	case "bridge", "mnemonic-only":
		return qpqc.Shake256([]byte(words), 32), nil
	case "adapter", "":
		addr, err := canonicalPQCAddress(address)
		if err != nil {
			return nil, err
		}
		return qpqc.Shake256([]byte("qorechain:pqc:v1|"+addr+"|"+words), 32), nil
	default:
		return nil, fmt.Errorf("unknown derivation %q (use adapter|bridge)", derivation)
	}
}

// canonicalPQCAddress returns the lower-case bech32 form of an account
// address, the form the address-bound derivation is defined on.
func canonicalPQCAddress(address string) (string, error) {
	a, err := sdk.AccAddressFromBech32(strings.TrimSpace(address))
	if err != nil {
		return "", fmt.Errorf("address %q is not a bech32 account address: %w", address, err)
	}
	return a.String(), nil
}

// canonicalMnemonic returns a BIP-39 phrase as lower-case words separated by
// single spaces, and refuses a phrase that is not a valid mnemonic (unknown
// word, wrong length or checksum).
func canonicalMnemonic(mnemonic string) (string, error) {
	words := strings.Join(strings.Fields(strings.ToLower(mnemonic)), " ")
	if words == "" {
		return "", fmt.Errorf("empty mnemonic")
	}
	// MnemonicToByteArray checks the word list, the word count and the
	// checksum (IsMnemonicValid alone does not check the checksum).
	if _, err := bip39.MnemonicToByteArray(words); err != nil {
		return "", fmt.Errorf("the phrase is not a valid BIP-39 mnemonic (check the words, their number and their order): %w", err)
	}
	return words, nil
}

// getCmdRecoverPQCKey deterministically reconstructs an account's ML-DSA-87 key
// from its BIP-39 mnemonic using the ecosystem-standard derivation, so a key can
// be recovered (or reproduced on a new host) without a random keygen. The
// mnemonic is read from stdin so it never lands in shell history or process args.
func getCmdRecoverPQCKey() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "recover-key [name] [address]",
		Short: "Recover a Dilithium-5 key deterministically from a mnemonic (read from stdin)",
		Long: `Reconstruct the ML-DSA-87 keypair for [address] from its BIP-39 mnemonic,
using the address-bound derivation
shake256("qorechain:pqc:v1|" + address + "|" + mnemonic) as the FIPS-204 seed.

Both inputs are canonicalised first: the address as the lower-case bech32
string of the account, the mnemonic as its valid BIP-39 words in lower case
separated by single spaces. That is the form the Go SDK's unified account and
the wallet adapter derive from, so the recovered key matches a key registered
from them. An address that is not bech32, or a phrase that is not a valid
BIP-39 mnemonic, is refused.

Only derived keys can be recovered: a key made by ` + "`tx pqc gen-key`" + ` is random
and exists only in its key file.

The mnemonic is read from STDIN. The private key is stored under
<home>/pqc/<name>.dilithium (0600) for use with ` + "`tx pqc cosign`" + `:

  echo "<24 words>" | qorechaind tx pqc recover-key mykey <qor1address>`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			name, address := args[0], args[1]
			data, err := io.ReadAll(cmd.InOrStdin())
			if err != nil {
				return err
			}
			mnemonic := strings.TrimSpace(string(data))
			if mnemonic == "" {
				return fmt.Errorf("no mnemonic on stdin (pipe the BIP-39 phrase in)")
			}
			// Two derivations exist in the ecosystem — pick the one the key was
			// registered with. "adapter" (SDK/@qorechain/wallet-adapter, address-
			// bound) vs "bridge" (@qorechain/chain-bridge, faucet-api / dashboard
			// backends — mnemonic only).
			derivation, _ := cmd.Flags().GetString("derivation")
			warnLegacyDerivation(cmd, derivation)
			seed, err := deriveDilithiumSeed(derivation, address, mnemonic)
			if err != nil {
				return err
			}
			pk, sk, err := qpqc.MLDSA87.KeygenFromSeed(seed)
			if err != nil {
				return fmt.Errorf("keygen from seed: %w", err)
			}
			force, _ := cmd.Flags().GetBool(flagForce)
			if err := storeNewPQCKey(cmd, clientCtx.HomeDir, name, sk, force); err != nil {
				return err
			}
			fmt.Printf("recovered Dilithium-5 private key: %s\n", pqcKeyPath(clientCtx.HomeDir, name))
			fmt.Printf("public_key_hex: %s\n", hex.EncodeToString(pk))
			return nil
		},
	}
	cmd.Flags().String("derivation", "adapter", "seed derivation: adapter (shake256(\"qorechain:pqc:v1|addr|mnemonic\"), SDK/wallet-adapter) | bridge (deprecated: shake256(mnemonic), chain-bridge/faucet-api)")
	cmd.Flags().Bool(flagForce, false, "replace an existing key file of this name, keeping the old one as <name>.dilithium.bak-<unix-time>")
	flags.AddTxFlagsToCmd(cmd)
	return cmd
}

const flagForce = "force"

// warnLegacyDerivation flags the mnemonic-only "bridge" derivation. It gives
// every address of a mnemonic the same post-quantum key and remains only so
// keys registered with it can be recovered and rotated away.
func warnLegacyDerivation(cmd *cobra.Command, derivation string) {
	if derivation == "bridge" || derivation == "mnemonic-only" {
		fmt.Fprintln(cmd.ErrOrStderr(), "WARNING: the bridge (mnemonic-only) derivation is deprecated: it gives every "+
			"address of a mnemonic the same post-quantum key. Rotate to the adapter derivation with "+
			"`tx pqc rotate-key --old-derivation bridge --new-derivation adapter`.")
	}
}

// storeNewPQCKey writes a private key under <home>/pqc/<name>.dilithium without
// ever silently replacing one. A registered key that is overwritten is lost
// for good: registration is one-shot and rotation needs the old key. With force the existing file is first renamed to a
// timestamped backup.
func storeNewPQCKey(cmd *cobra.Command, home, name string, sk []byte, force bool) error {
	if err := os.MkdirAll(pqcKeyDir(home), 0o700); err != nil {
		return err
	}
	path := pqcKeyPath(home, name)
	if _, err := os.Lstat(path); err == nil {
		if !force {
			return fmt.Errorf("%s already exists; if that key is registered on-chain, replacing it loses the "+
				"account's post-quantum key for good. Pick another name, or pass --%s to keep it as a backup "+
				"and write the new key", path, flagForce)
		}
		backup := fmt.Sprintf("%s.bak-%d", path, time.Now().Unix())
		if _, err := os.Lstat(backup); err == nil {
			return fmt.Errorf("backup %s already exists; retry in a second", backup)
		}
		if err := os.Rename(path, backup); err != nil {
			return fmt.Errorf("back up %s: %w", path, err)
		}
		fmt.Fprintf(cmd.ErrOrStderr(), "kept the previous key as %s\n", backup)
	} else if !os.IsNotExist(err) {
		return err
	}
	return writeKeyFileSync(path, []byte(hex.EncodeToString(sk)))
}

// proofOfPossession signs the registration proof with a local key and checks
// it against the public key being registered, so a mismatched key file is
// caught before anything is broadcast.
func proofOfPossession(home, keyName, chainID string, algo types.AlgorithmID, sender string, pub []byte) ([]byte, error) {
	if algo != types.AlgorithmDilithium5 {
		return nil, fmt.Errorf("--%s signs with ML-DSA-87 (dilithium5) keys only", flagPQCKey)
	}
	sk, err := loadPQCPrivKey(home, keyName)
	if err != nil {
		return nil, err
	}
	bz := types.ProofOfPossessionSignBytes(chainID, uint32(algo), sender, pub)
	sig, err := qpqc.MLDSA87.Sign(sk, bz)
	if err != nil {
		return nil, fmt.Errorf("proof of possession: %w", err)
	}
	if !qpqc.MLDSA87.Verify(pub, bz, sig) {
		return nil, fmt.Errorf("the key %q does not match the public key being registered", keyName)
	}
	return sig, nil
}

func pqcKeyDir(home string) string { return filepath.Join(home, "pqc") }
func pqcKeyPath(home, name string) string {
	return filepath.Join(pqcKeyDir(home), name+".dilithium")
}

// getCmdGenPQCKey generates a Dilithium-5 keypair, stores the private key under
// <home>/pqc/<name>.dilithium (0600), and prints the public key hex so it can be
// registered with `tx pqc register-key <pubkey-hex> hybrid`.
func getCmdGenPQCKey() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "gen-key [name]",
		Short: "Generate and store a Dilithium-5 key for client-side hybrid signing",
		Long: `Generate a Dilithium-5 (ML-DSA-87) keypair via the PQC FFI, store the
private key under <home>/pqc/<name>.dilithium (mode 0600), and print the public
key hex. Register it on-chain with:

  qorechaind tx pqc register-key <printed-pubkey-hex> hybrid --from <key>

then sign transactions with ` + "`tx pqc cosign`" + `.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			name := args[0]
			force, _ := cmd.Flags().GetBool(flagForce)
			path := pqcKeyPath(clientCtx.HomeDir, name)
			if _, err := os.Lstat(path); err == nil && !force {
				return fmt.Errorf("%s already exists; if that key is registered on-chain, replacing it loses the "+
					"account's post-quantum key for good. Pick another name, or pass --%s to keep it as a backup "+
					"and write a new key", path, flagForce)
			}
			pk, sk, err := qpqc.MLDSA87.Keygen()
			if err != nil {
				return fmt.Errorf("dilithium keygen: %w", err)
			}
			if err := storeNewPQCKey(cmd, clientCtx.HomeDir, name, sk, force); err != nil {
				return err
			}
			fmt.Printf("stored Dilithium-5 private key: %s\n", path)
			fmt.Printf("public_key_hex: %s\n", hex.EncodeToString(pk))
			fmt.Printf("\nregister it on-chain:\n  qorechaind tx pqc register-key %s hybrid --from <key>\n", hex.EncodeToString(pk))
			return nil
		},
	}
	cmd.Flags().Bool(flagForce, false, "replace an existing key file of this name, keeping the old one as <name>.dilithium.bak-<unix-time>")
	flags.AddTxFlagsToCmd(cmd)
	return cmd
}

// getCmdCosign co-signs a generate-only transaction with a Dilithium-5 hybrid
// extension AND the account's classical secp256k1 signature, then broadcasts it.
// This is the client side of the chain's PQC hybrid verification.
func getCmdCosign() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "cosign [unsigned-tx.json]",
		Short: "PQC+classical sign a generate-only tx and broadcast it (or print it, or estimate its gas)",
		Long: `Attach a Dilithium-5 hybrid signature (and the account's classical
secp256k1 signature) to a transaction and broadcast it. Produce the input with
any tx command using --generate-only, e.g.:

  qorechaind tx bank send <from> <to> 1000uqor --generate-only > tx.json
  qorechaind tx pqc cosign tx.json --from <from> --pqc-key <name> --chain-id <id>

The --pqc-key name refers to a key created with ` + "`tx pqc gen-key`" + `.

The standard tx flags are honoured: --generate-only prints the signed tx as
JSON instead of broadcasting it (submit it later with ` + "`tx broadcast`" + `);
--offline does the same without contacting a node and needs --account-number,
--sequence and --sign-bytes v1|v2; --dry-run simulates it and prints the gas
estimate.

The classical signature is DIRECT by default. --sign-mode textual signs the
SIGN_MODE_TEXTUAL screens instead, which is what a Ledger signs (a Ledger
key gets textual without the flag). amino-json and direct-aux are refused:
neither can cover the PQC extension.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			pqcKeyName, _ := cmd.Flags().GetString("pqc-key")
			if pqcKeyName == "" {
				return fmt.Errorf("--pqc-key is required (a key created with `tx pqc gen-key`)")
			}

			// 1. Decode the generate-only tx into a raw protobuf Tx so we can read
			//    its messages, memo, timeout, and fee directly.
			bz, err := os.ReadFile(args[0])
			if err != nil {
				return err
			}
			var rawTx txtypes.Tx
			if err := clientCtx.Codec.UnmarshalJSON(bz, &rawTx); err != nil {
				return fmt.Errorf("decode unsigned tx: %w", err)
			}
			if rawTx.Body == nil || rawTx.AuthInfo == nil {
				return fmt.Errorf("unsigned tx is missing body or auth_info")
			}

			// 2. Load the PQC signing key and cosign+broadcast the messages.
			sk, err := loadPQCPrivKey(clientCtx.HomeDir, pqcKeyName)
			if err != nil {
				return err
			}
			// Every field of the body (timeout height and timestamp, unordered,
			// memo, extension options) and the auth info's fee and tip are
			// signed as given; only signer infos and signatures are this
			// command's own.
			return hybridCosignBroadcast(cmd, clientCtx, rawTx.Body, rawTx.AuthInfo.Fee, rawTx.AuthInfo.Tip, sk)
		},
	}
	cmd.Flags().String("pqc-key", "", "name of the Dilithium key (created with `tx pqc gen-key`)")
	addSignBytesFlag(cmd)
	flags.AddTxFlagsToCmd(cmd)
	return cmd
}

// hybridCosignBroadcast assembles a TxRaw carrying a Dilithium-5 hybrid extension
// (PQC-signed with pqcSk over frame(B0, authInfo)) plus the from account's
// classical secp256k1 signature, then broadcasts it. This is the shared core of
// `tx pqc cosign` and `tx pqc rotate-key` — anything that must submit a
// PQC-required tx from a key held locally as an ML-DSA-87 secret.
// flagSignBytes selects the hybrid sign-bytes form. "auto" asks the chain.
const flagSignBytes = "sign-bytes"

func addSignBytesFlag(cmd *cobra.Command) {
	cmd.Flags().String(flagSignBytes, "auto",
		"hybrid sign-bytes form: auto (ask the chain whether "+types.FeaturePQCSignBytesV2+
			" is enabled; on a node without that query, whether the "+types.SignBytesV2Upgrade+
			" upgrade has been applied, or the name it shipped under earlier), v1 or v2")
}

// resolveSignBytes picks the form to sign. One binary must sign for a network
// that has upgraded (v2 only) and for one that has not (v1 only): the chain
// accepts exactly one form at any height, never both. "auto" asks the node the
// command talks to (autoSignBytes), so the answer follows that network.
func resolveSignBytes(cmd *cobra.Command, clientCtx client.Context) (int, error) {
	mode, _ := cmd.Flags().GetString(flagSignBytes)
	switch mode {
	case "v1":
		return 1, nil
	case "v2":
		return 2, nil
	case "", "auto":
	default:
		return 0, fmt.Errorf("--%s must be auto, v1 or v2, got %q", flagSignBytes, mode)
	}
	if clientCtx.Offline {
		return 0, fmt.Errorf("--%s auto asks the node, which --offline forbids; pass --%s v1 or v2", flagSignBytes, flagSignBytes)
	}
	pq := types.NewQueryClient(clientCtx)
	uq := upgradetypes.NewQueryClient(clientCtx)
	return autoSignBytes(clientCtx.ChainID,
		func() ([]*types.ProtocolFeatureStatus, error) {
			res, err := pq.ProtocolFeatures(cmd.Context(), &types.QueryProtocolFeaturesRequest{})
			if err != nil {
				return nil, err
			}
			return res.Features, nil
		},
		func(name string) (int64, error) {
			res, err := uq.AppliedPlan(cmd.Context(), &upgradetypes.QueryAppliedPlanRequest{Name: name})
			if err != nil {
				return 0, err
			}
			return res.Height, nil
		})
}

// autoSignBytes is the "auto" choice. It reads the chain's protocol features
// first: the chain verifies exactly the form that pqc-sign-bytes-v2 selects,
// so v2 when that switch is listed and enabled, v1 when the read succeeds
// without it. The applied-plan oracle answered v1 on a fresh chain (a devnet
// or a fork) that reuses a public network's chain-id but enables every switch
// at genesis, and so verifies v2 from block 1. Only when the features cannot
// be read (an older node without the query) does it fall back to asking
// whether the switch's upgrade plan was applied, under every name it shipped
// under.
func autoSignBytes(chainID string, features func() ([]*types.ProtocolFeatureStatus, error), appliedHeight func(name string) (int64, error)) (int, error) {
	if fs, err := features(); err == nil {
		for _, f := range fs {
			if f != nil && f.Name == types.FeaturePQCSignBytesV2 && f.Enabled {
				return 2, nil
			}
		}
		return 1, nil
	}
	// Ask for every name the switch has shipped under: a network that took it
	// under the earlier name keeps that record and no other.
	applied := make(map[string]int64, len(types.SignBytesV2Upgrades))
	for _, name := range types.SignBytesV2Upgrades {
		h, err := appliedHeight(name)
		if err != nil {
			return 0, fmt.Errorf("cannot ask the node whether %s is applied (%w); pass --%s v1 or v2",
				name, err, flagSignBytes)
		}
		applied[name] = h
	}
	return types.SignBytesVersionForApplied(chainID, applied), nil
}

func hybridCosignBroadcast(cmd *cobra.Command, clientCtx client.Context, body *txtypes.TxBody, fee *txtypes.Fee, tip *txtypes.Tip, pqcSk []byte) error {
	if body == nil || len(body.Messages) == 0 {
		return fmt.Errorf("the transaction carries no message")
	}
	version, err := resolveSignBytes(cmd, clientCtx)
	if err != nil {
		return err
	}
	if clientCtx.Simulate && clientCtx.Offline {
		return fmt.Errorf("--%s needs the node, which --%s forbids", flags.FlagDryRun, flags.FlagOffline)
	}
	// Resolve the signing account (classical secp256k1 key). With
	// --generate-only, --from may have been given as an address; the key must
	// still be in the keyring, because this command signs.
	var fromRec *keyring.Record
	if clientCtx.FromName != "" {
		fromRec, err = clientCtx.Keyring.Key(clientCtx.FromName)
	} else {
		fromRec, err = clientCtx.Keyring.KeyByAddress(clientCtx.FromAddress)
	}
	if err != nil {
		return err
	}
	fromPub, err := fromRec.GetPubKey()
	if err != nil {
		return err
	}
	fromAddr, err := fromRec.GetAddress()
	if err != nil {
		return err
	}
	signMode, err := resolveClassicalSignMode(cmd, clientCtx, fromRec)
	if err != nil {
		return err
	}
	accNum, seq, err := signerAccountNumberSequence(cmd, clientCtx, fromAddr)
	if err != nil {
		return err
	}
	// An unordered transaction carries no signer sequence: its body's
	// timeout_timestamp is its nonce, and the chain refuses a sequence on it.
	if body.Unordered {
		seq = 0
	}

	// AuthInfo: single signer (from account's secp256k1 key) in the chosen
	// classical sign mode + fee. The mode is part of the auth info, so the
	// PQC signature below covers it.
	pubAny, err := codectypes.NewAnyWithValue(fromPub)
	if err != nil {
		return err
	}
	authInfo := &txtypes.AuthInfo{
		SignerInfos: []*txtypes.SignerInfo{{
			PublicKey: pubAny,
			ModeInfo: &txtypes.ModeInfo{Sum: &txtypes.ModeInfo_Single_{
				Single: &txtypes.ModeInfo_Single{Mode: signMode},
			}},
			Sequence: seq,
		}},
		Fee: fee,
		Tip: tip,
	}
	authInfoBytes, err := authInfo.Marshal()
	if err != nil {
		return err
	}

	// B0 = canonical body bytes WITHOUT the PQC extension (the chain re-derives
	// the same B0 by stripping the extension).
	// Every other field of the input body is kept as it is, and so signed by
	// both signatures; a hybrid extension already in the input is replaced.
	bodyNoExt := cosignBodyWithoutPQCExt(body)
	b0, err := bodyNoExt.Marshal()
	if err != nil {
		return err
	}

	// PQC sign-bytes in the form this network verifies at its current height.
	signBytes := types.HybridSignBytes(clientCtx.ChainID, b0, authInfoBytes)
	if version == 1 {
		signBytes = types.HybridSignBytesLegacy(b0, authInfoBytes)
	}
	pqcSig, err := qpqc.MLDSA87.Sign(pqcSk, signBytes)
	if err != nil {
		return fmt.Errorf("dilithium sign: %w", err)
	}

	// Wire body WITH the PQC hybrid extension (proto-encoded so the chain's tx
	// decoder can resolve the registered type URL).
	ext := types.PQCHybridSignature{AlgorithmID: types.AlgorithmDilithium5, PQCSignature: pqcSig}
	extVal, err := ext.Marshal()
	if err != nil {
		return err
	}
	bodyWithExt := *bodyNoExt
	bodyWithExt.ExtensionOptions = append(append([]*codectypes.Any(nil), bodyNoExt.ExtensionOptions...),
		&codectypes.Any{TypeUrl: types.HybridSigTypeURL, Value: extVal})
	bodyWithExtBytes, err := bodyWithExt.Marshal()
	if err != nil {
		return err
	}

	// Classical secp256k1 signature over the FINAL body, the PQC extension
	// included: SignDoc{bodyWithExt, authInfo} for DIRECT, or the textual
	// rendering of the same bytes for TEXTUAL. Either way it is made after the
	// extension is attached; signing first and attaching after changes the
	// bytes the classical signature covers and the chain refuses it.
	var classicalSignBytes []byte
	switch signMode {
	case signing.SignMode_SIGN_MODE_TEXTUAL:
		classicalSignBytes, err = textualSignBytes(cmd, clientCtx, bodyWithExtBytes, authInfoBytes, fromAddr, fromPub, accNum, seq)
		if err != nil {
			return err
		}
	default:
		signDoc := &txtypes.SignDoc{
			BodyBytes:     bodyWithExtBytes,
			AuthInfoBytes: authInfoBytes,
			ChainId:       clientCtx.ChainID,
			AccountNumber: accNum,
		}
		classicalSignBytes, err = signDoc.Marshal()
		if err != nil {
			return err
		}
	}
	classicalSig, _, err := clientCtx.Keyring.Sign(fromRec.Name, classicalSignBytes, signMode)
	if err != nil {
		return fmt.Errorf("classical sign: %w", err)
	}

	txRaw := &txtypes.TxRaw{
		BodyBytes:     bodyWithExtBytes,
		AuthInfoBytes: authInfoBytes,
		Signatures:    [][]byte{classicalSig},
	}
	txBytes, err := txRaw.Marshal()
	if err != nil {
		return err
	}
	return deliverSignedTx(cmd, clientCtx, txBytes)
}

// cosignBodyWithoutPQCExt is a copy of body without any hybrid signature
// extension: B0, as the chain re-derives it from the final body (it drops
// only that extension and keeps every other field and the order of the other
// extensions).
func cosignBodyWithoutPQCExt(body *txtypes.TxBody) *txtypes.TxBody {
	out := *body
	out.ExtensionOptions = nil
	for _, o := range body.ExtensionOptions {
		if o != nil && o.GetTypeUrl() == types.HybridSigTypeURL {
			continue
		}
		out.ExtensionOptions = append(out.ExtensionOptions, o)
	}
	return &out
}

// resolveClassicalSignMode picks the sign mode of the classical signature.
// DIRECT stays the default. TEXTUAL is what a hardware wallet signs (the
// Ledger Cosmos app has no DIRECT), so it is also chosen for a Ledger key
// when --sign-mode is not given; the SDK would otherwise pick amino-json for
// it. Amino JSON and DIRECT_AUX are refused: neither can commit to the PQC
// extension (the SDK refuses to build an amino JSON sign doc for a body with
// extension options).
func resolveClassicalSignMode(cmd *cobra.Command, clientCtx client.Context, rec *keyring.Record) (signing.SignMode, error) {
	mode := clientCtx.SignModeStr
	if !cmd.Flags().Changed(flags.FlagSignMode) {
		mode = ""
		if rec.GetType() == keyring.TypeLedger {
			mode = flags.SignModeTextual
		}
	}
	switch mode {
	case "", flags.SignModeDirect:
		return signing.SignMode_SIGN_MODE_DIRECT, nil
	case flags.SignModeTextual:
		// The screens show amounts in the chain's display denom, read from
		// the node; rendered without it they differ from what the chain
		// recomputes and the signature would not verify.
		if clientCtx.Offline {
			return 0, fmt.Errorf("--%s textual needs the node for the denom metadata the screens are rendered with, which --%s forbids; use --%s with --%s and --%s instead",
				flags.FlagSignMode, flags.FlagOffline, flags.FlagGenerateOnly, flags.FlagAccountNumber, flags.FlagSequence)
		}
		return signing.SignMode_SIGN_MODE_TEXTUAL, nil
	default:
		return 0, fmt.Errorf("--%s %s cannot sign a transaction that carries the PQC hybrid extension; use direct, or textual for a hardware wallet", flags.FlagSignMode, mode)
	}
}

// textualCoinMetadata returns the denom metadata source for textual
// rendering. It is bound to the command's own client context, so --node is
// honoured (the client TxConfig built in root.go queries the node that was
// configured before the flags were read). A test replaces it.
var textualCoinMetadata = func(clientCtx client.Context) textual.CoinMetadataQueryFn {
	return authtxconfig.NewGRPCCoinMetadataQueryFn(clientCtx)
}

// textualSignBytes returns the SIGN_MODE_TEXTUAL sign bytes (the ADR-050
// screens a hardware wallet shows and signs) of the final transaction, as the
// chain's signature check recomputes them. Coin amounts are rendered with the
// chain's denom metadata, read from the node.
func textualSignBytes(cmd *cobra.Command, clientCtx client.Context, body, authInfo []byte, from sdk.AccAddress, pub cryptotypes.PubKey, accNum, seq uint64) ([]byte, error) {
	unsigned, err := (&txtypes.TxRaw{BodyBytes: body, AuthInfoBytes: authInfo, Signatures: [][]byte{{}}}).Marshal()
	if err != nil {
		return nil, err
	}
	tx, err := clientCtx.TxConfig.TxDecoder()(unsigned)
	if err != nil {
		return nil, fmt.Errorf("decode tx for textual signing: %w", err)
	}
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	h, err := textual.NewSignModeHandler(textual.SignModeOptions{
		CoinMetadataQuerier: textualCoinMetadata(clientCtx),
		FileResolver:        clientCtx.InterfaceRegistry,
	})
	if err != nil {
		return nil, err
	}
	bz, err := authsigning.GetSignBytesAdapter(ctx, txsigning.NewHandlerMap(h), signing.SignMode_SIGN_MODE_TEXTUAL,
		authsigning.SignerData{Address: from.String(), ChainID: clientCtx.ChainID, AccountNumber: accNum, Sequence: seq, PubKey: pub}, tx)
	if err != nil {
		return nil, fmt.Errorf("textual sign bytes: %w", err)
	}
	return bz, nil
}

// signerAccountNumberSequence returns the signer's account number and
// sequence: from --account-number and --sequence when both are given (required
// with --offline), else from the node.
func signerAccountNumberSequence(cmd *cobra.Command, clientCtx client.Context, addr sdk.AccAddress) (uint64, uint64, error) {
	f := cmd.Flags()
	if f.Changed(flags.FlagAccountNumber) && f.Changed(flags.FlagSequence) {
		accNum, _ := f.GetUint64(flags.FlagAccountNumber)
		seq, _ := f.GetUint64(flags.FlagSequence)
		return accNum, seq, nil
	}
	if clientCtx.Offline {
		return 0, 0, fmt.Errorf("--%s requires --%s and --%s", flags.FlagOffline, flags.FlagAccountNumber, flags.FlagSequence)
	}
	accNum, seq, err := clientCtx.AccountRetriever.GetAccountNumberSequence(clientCtx, addr)
	if err != nil {
		return 0, 0, fmt.Errorf("fetch account number/sequence: %w", err)
	}
	return accNum, seq, nil
}

// deliverSignedTx honours the standard tx flags for a fully signed tx:
// --dry-run simulates it and reports the gas estimate on stderr, as the SDK
// does; --generate-only and --offline print it as JSON on stdout (submit it
// later with `tx broadcast`); otherwise it is broadcast.
func deliverSignedTx(cmd *cobra.Command, clientCtx client.Context, txBytes []byte) error {
	if clientCtx.Simulate {
		res, err := txtypes.NewServiceClient(clientCtx).Simulate(cmd.Context(), &txtypes.SimulateRequest{TxBytes: txBytes})
		if err != nil {
			return fmt.Errorf("simulate: %w", err)
		}
		if res.GasInfo == nil {
			return fmt.Errorf("simulate: no gas info in the response")
		}
		fmt.Fprintf(cmd.ErrOrStderr(), "gas estimate: %d\n", res.GasInfo.GasUsed)
		return nil
	}
	if clientCtx.GenerateOnly || clientCtx.Offline {
		tx, err := clientCtx.TxConfig.TxDecoder()(txBytes)
		if err != nil {
			return err
		}
		json, err := clientCtx.TxConfig.TxJSONEncoder()(tx)
		if err != nil {
			return err
		}
		return clientCtx.PrintString(string(json) + "\n")
	}
	res, err := clientCtx.BroadcastTx(txBytes)
	if err != nil {
		return err
	}
	return clientCtx.PrintProto(res)
}

// getCmdRotatePQCKey rotates an account's ML-DSA-87 key to a NEW key of the same
// algorithm in one shot: it recovers the OLD (currently-registered) key from the
// mnemonic, derives or generates the NEW key, dual-signs the domain-separated
// rotation bytes with both, and submits MsgRotatePQCKey cosigned (hybrid) with
// the OLD key — because the account still holds a PQC key, the rotation tx itself
// must pass the PQC hybrid ante under the old key. After success the NEW private
// key is stored locally for future signing.
//
// The canonical use case is moving a legacy-derived key (chain-bridge /
// mnemonic-only, `--old-derivation bridge`) onto the canonical address-bound
// derivation (`--new-derivation adapter`). See [[chain-pqc-standards-migration]].
func getCmdRotatePQCKey() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rotate-key",
		Short: "Rotate your ML-DSA-87 key to a new key of the same algorithm (mnemonic on stdin)",
		Long: `Replace your account's PQC key with a NEW key of the SAME algorithm,
to move a legacy-derived key onto the canonical derivation, or to retire a
compromised key. The mnemonic is read from STDIN. Both the OLD and NEW keys sign
the domain-separated bytes "qorechain-pqc-rotate-v1|chainid|algo|address|old|new";
the rotation tx is cosigned (hybrid) with the old key so it passes the PQC ante.

  # move a chain-bridge (legacy) key to the canonical adapter derivation
  echo "<24 words>" | qorechaind tx pqc rotate-key \
    --from mykey --old-derivation bridge --new-derivation adapter \
    --fees 50000uqor --chain-id qorechain-diana

  # rotate a compromised key to a fresh random key stored locally as <name>
  echo "<24 words>" | qorechaind tx pqc rotate-key \
    --from mykey --old-derivation adapter --new-random --new-key-out mykey-new \
    --fees 50000uqor --chain-id qorechain-diana

The transaction uses --gas (500000 when not given), so --fees must cover that
gas at the network's minimum gas price: 50000uqor at 0.1 uqor per gas unit.
The mnemonic is canonicalised as for recover-key, and --old-derivation must
name the derivation the current key was registered with (bridge by default,
adapter for keys from the SDK or the wallet adapter).`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			address := clientCtx.GetFromAddress().String()
			if address == "" {
				return fmt.Errorf("--from is required (the account whose key is rotating)")
			}

			// A random key exists only in this process: rotating to it without
			// saving it would leave the account with a PQC key nobody holds.
			outName, _ := cmd.Flags().GetString("new-key-out")
			if newRandom, _ := cmd.Flags().GetBool("new-random"); newRandom && outName == "" && !clientCtx.Simulate {
				return fmt.Errorf("refusing to rotate to a key that would not be saved: --new-random needs --new-key-out <name>")
			}
			if outName != "" && !clientCtx.Simulate {
				if _, err := os.Stat(pqcKeyPath(clientCtx.HomeDir, outName)); err == nil {
					return fmt.Errorf("%s already exists; pick another --new-key-out name", pqcKeyPath(clientCtx.HomeDir, outName))
				}
			}

			data, err := io.ReadAll(cmd.InOrStdin())
			if err != nil {
				return err
			}
			mnemonic := strings.TrimSpace(string(data))
			if mnemonic == "" {
				return fmt.Errorf("no mnemonic on stdin (pipe the BIP-39 phrase in)")
			}

			// 1. Recover the OLD (currently-registered) key.
			oldDeriv, _ := cmd.Flags().GetString("old-derivation")
			warnLegacyDerivation(cmd, oldDeriv)
			oldSeed, err := deriveDilithiumSeed(oldDeriv, address, mnemonic)
			if err != nil {
				return fmt.Errorf("old key: %w", err)
			}
			oldPub, oldSk, err := qpqc.MLDSA87.KeygenFromSeed(oldSeed)
			if err != nil {
				return fmt.Errorf("recover old key: %w", err)
			}

			// 2. Derive or generate the NEW key.
			var newPub, newSk []byte
			if newRandom, _ := cmd.Flags().GetBool("new-random"); newRandom {
				newPub, newSk, err = qpqc.MLDSA87.Keygen()
				if err != nil {
					return fmt.Errorf("generate new key: %w", err)
				}
			} else {
				newDeriv, _ := cmd.Flags().GetString("new-derivation")
				if newDeriv == "bridge" || newDeriv == "mnemonic-only" {
					return fmt.Errorf("refusing to rotate onto the deprecated bridge (mnemonic-only) derivation; use adapter or --new-random")
				}
				newSeed, derr := deriveDilithiumSeed(newDeriv, address, mnemonic)
				if derr != nil {
					return fmt.Errorf("new key: %w", derr)
				}
				newPub, newSk, err = qpqc.MLDSA87.KeygenFromSeed(newSeed)
				if err != nil {
					return fmt.Errorf("derive new key: %w", err)
				}
			}
			if hex.EncodeToString(oldPub) == hex.EncodeToString(newPub) {
				return fmt.Errorf("new key equals old key — pick a different --new-derivation or use --new-random")
			}

			// 3. Dual-sign the rotation bytes (algorithm is Dilithium-5 for these
			//    ecosystem-derived keys — the chain re-derives with acct.AlgorithmID).
			signBytes := types.RotationSignBytes(clientCtx.ChainID, uint32(types.AlgorithmDilithium5), address, oldPub, newPub)
			oldSig, err := qpqc.MLDSA87.Sign(oldSk, signBytes)
			if err != nil {
				return fmt.Errorf("old-key rotation sign: %w", err)
			}
			newSig, err := qpqc.MLDSA87.Sign(newSk, signBytes)
			if err != nil {
				return fmt.Errorf("new-key rotation sign: %w", err)
			}

			// 4. Store the NEW private key locally, durably and before anything
			//    is broadcast or printed, so the account can sign with it once the
			//    rotation lands. A dry run rotates nothing and stores nothing.
			if outName != "" && !clientCtx.Simulate {
				if err := os.MkdirAll(pqcKeyDir(clientCtx.HomeDir), 0o700); err != nil {
					return err
				}
				if err := writeKeyFileSync(pqcKeyPath(clientCtx.HomeDir, outName), []byte(hex.EncodeToString(newSk))); err != nil {
					return err
				}
				fmt.Fprintf(cmd.ErrOrStderr(), "stored new Dilithium-5 private key: %s\n", pqcKeyPath(clientCtx.HomeDir, outName))
			}
			// Informational lines go to STDERR so stdout carries ONLY the broadcast
			// response — keeps `-o json` parseable for scripts / QoreX.
			fmt.Fprintf(cmd.ErrOrStderr(), "old_public_key: %s\nnew_public_key: %s\n", hex.EncodeToString(oldPub), hex.EncodeToString(newPub))

			// 5. Build MsgRotatePQCKey and cosign+broadcast with the OLD key.
			msg := &types.MsgRotatePQCKey{
				Sender:       address,
				OldPublicKey: oldPub,
				NewPublicKey: newPub,
				OldSignature: oldSig,
				NewSignature: newSig,
			}
			if err := msg.ValidateBasic(); err != nil {
				return err
			}
			msgAny, err := codectypes.NewAnyWithValue(msg)
			if err != nil {
				return err
			}
			feeStr, _ := cmd.Flags().GetString(flags.FlagFees)
			feeCoins, err := sdk.ParseCoinsNormalized(feeStr)
			if err != nil {
				return fmt.Errorf("invalid --fees %q: %w", feeStr, err)
			}
			gasLimit, _ := cmd.Flags().GetString(flags.FlagGas)
			gas := uint64(500000)
			if gasLimit != "" && gasLimit != flags.GasFlagAuto {
				if g, perr := strconv.ParseUint(gasLimit, 10, 64); perr == nil {
					gas = g
				}
			}
			fee := &txtypes.Fee{Amount: feeCoins, GasLimit: gas}
			return hybridCosignBroadcast(cmd, clientCtx, &txtypes.TxBody{Messages: []*codectypes.Any{msgAny}}, fee, nil, oldSk)
		},
	}
	cmd.Flags().String("old-derivation", "bridge", "derivation of the CURRENT key: bridge (shake256(mnemonic), chain-bridge/faucet-api) | adapter (address-bound, SDK/wallet-adapter)")
	cmd.Flags().String("new-derivation", "adapter", "derivation of the NEW key when not --new-random: adapter | bridge")
	cmd.Flags().Bool("new-random", false, "rotate to a fresh random key instead of a mnemonic-derived one (requires --new-key-out)")
	cmd.Flags().String("new-key-out", "", "store the new private key under <home>/pqc/<name>.dilithium for future signing")
	addSignBytesFlag(cmd)
	flags.AddTxFlagsToCmd(cmd)
	return cmd
}

// The PQC sign-bytes are built by types.HybridSignBytes, shared with the chain's
// ante handler so the two cannot drift.

// writeKeyFileSync creates path exclusively with mode 0600, writes bz and
// syncs it, so a key written before a broadcast survives a crash and never
// replaces an existing key.
func writeKeyFileSync(path string, bz []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(bz); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func loadPQCPrivKey(home, name string) ([]byte, error) {
	raw, err := os.ReadFile(pqcKeyPath(home, name))
	if err != nil {
		return nil, fmt.Errorf("load PQC key %q: %w (generate one with `tx pqc gen-key`)", name, err)
	}
	return hex.DecodeString(string(raw))
}

// SignMLDSA87WithKey signs msg with the local ML-DSA-87 key keyName (the QCB
// attestation commands use it).
func SignMLDSA87WithKey(home, keyName string, msg []byte) ([]byte, error) {
	sk, err := loadPQCPrivKey(home, keyName)
	if err != nil {
		return nil, err
	}
	return qpqc.MLDSA87.Sign(sk, msg)
}
