package cli

import (
	"encoding/hex"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/client/tx"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/bridge/types"
	pqccli "github.com/qorechain/qorechain-core/x/pqc/client/cli"
)

// QCB (v3.2.9) transaction commands.
// Every QCB message must be the signer's own hybrid PQC-signed transaction:
// build it with --generate-only and sign with `tx pqc cosign`, or use the
// hybrid signing flow the account is set up for.

const (
	flagQCBPQCKey    = "pqc-key"
	flagQCBSignature = "pqc-signature"
	flagQCBDstTxRef  = "dst-tx-ref"
	flagQCBReason    = "reason"
)

func qcbTxCommands() []*cobra.Command {
	return []*cobra.Command{
		cmdQCBAttestDeposit(), cmdQCBAttestWithdrawal(), cmdQCBWithdraw(), cmdQCBReleaseSignature(),
		cmdQCBSetRoute(), cmdQCBSetAsset(), cmdQCBSetParams(), cmdQCBCancelChange(), cmdQCBGuardian(),
		cmdQCBResolveChallenge(), cmdQCBProveDeposit(), cmdQCBEthBootstrap(), cmdQCBCancelWithdrawal(),
		cmdQCBProveNotReleased(), cmdQCBFinaliseDeposit(), cmdQCBSweepFees(),
	}
}

func qcbBroadcast(cmd *cobra.Command, clientCtx client.Context, msg sdk.Msg) error {
	if v, ok := msg.(interface{ ValidateBasic() error }); ok {
		if err := v.ValidateBasic(); err != nil {
			return err
		}
	}
	return tx.GenerateOrBroadcastTxCLI(clientCtx, cmd.Flags(), msg)
}

// qcbAttestSignature signs the attestation payload with --pqc-key, or takes
// --pqc-signature (hex) made elsewhere (an HSM, the attestor service).
func qcbAttestSignature(cmd *cobra.Command, clientCtx client.Context, payload []byte) ([]byte, error) {
	if keyName, _ := cmd.Flags().GetString(flagQCBPQCKey); keyName != "" {
		return pqccli.SignMLDSA87WithKey(clientCtx.HomeDir, keyName, payload)
	}
	sigHex, _ := cmd.Flags().GetString(flagQCBSignature)
	if sigHex == "" {
		return nil, fmt.Errorf("give --%s (local ML-DSA-87 key) or --%s (hex)", flagQCBPQCKey, flagQCBSignature)
	}
	return hex.DecodeString(strings.TrimPrefix(sigHex, "0x"))
}

func qcbRoute(cmd *cobra.Command, clientCtx client.Context, name string) (types.QCBRoute, error) {
	res, err := types.NewQueryClient(clientCtx).QCBRoutes(cmd.Context(), &types.QueryQCBRoutesRequest{})
	if err != nil {
		return types.QCBRoute{}, err
	}
	for _, r := range res.Routes {
		if r.Route == name {
			return r, nil
		}
	}
	return types.QCBRoute{}, fmt.Errorf("route %s not found", name)
}

func addQCBAttestFlags(cmd *cobra.Command) {
	cmd.Flags().String(flagQCBPQCKey, "", "local ML-DSA-87 key (tx pqc gen-key) of the registered bridge validator, to sign the attestation")
	cmd.Flags().String(flagQCBSignature, "", "the attestation signature in hex, when signed elsewhere")
	flags.AddTxFlagsToCmd(cmd)
}

func cmdQCBAttestDeposit() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "qcb-attest-deposit [route] [nonce] [token-hex32] [recipient-hex32] [amount] [src-tx-ref-hex]",
		Short: "Attest a counterparty deposit (ML-DSA-87, QCB-WIRE-SPEC 2.5); the first attestation creates the record",
		Args:  cobra.ExactArgs(6),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			nonce, err := strconv.ParseUint(args[1], 10, 64)
			if err != nil {
				return err
			}
			d := types.QCBDepositData{Nonce: nonce, Token: args[2], Recipient: args[3], Amount: args[4], SrcTxRef: args[5]}
			if err := types.ValidateQCBDepositData(types.QCBRouteKind(args[0]), d); err != nil {
				return err
			}
			r, err := qcbRoute(cmd, clientCtx, args[0])
			if err != nil {
				return err
			}
			d = types.CanonicalQCBDepositData(d)
			vault, err := types.ParseHex32(r.Vault)
			if err != nil {
				return err
			}
			ch := types.QCBChainIDHash(clientCtx.ChainID)
			ref, _ := types.ParseHexBytes(d.SrcTxRef)
			amt, _ := types.ParseAmount(d.Amount)
			tok, _ := types.ParseHex32(d.Token)
			rec, _ := types.ParseHex32(d.Recipient)
			id := types.QCBDepositID(ch, r.CounterpartyChainId, vault, nonce)
			dg, err := types.QCBDepositDigest(types.QCBDepositFields{ChainIDHash: ch, SrcChainID: r.CounterpartyChainId,
				Vault: vault, Nonce: nonce, Token: tok, Recipient: rec, Amount: amt, SrcTxRef: ref})
			if err != nil {
				return err
			}
			sig, err := qcbAttestSignature(cmd, clientCtx, types.QCBAttestationSignBytes(clientCtx.ChainID, types.QCBAttestDeposit, id, dg[:]))
			if err != nil {
				return err
			}
			return qcbBroadcast(cmd, clientCtx, &types.MsgQCBAttest{Attestor: clientCtx.GetFromAddress().String(),
				Kind: types.QCBAttestDeposit, Route: args[0], Subject: types.FormatHex32(id), Deposit: &d, PQCSignature: sig})
		},
	}
	addQCBAttestFlags(cmd)
	return cmd
}

func cmdQCBAttestWithdrawal() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "qcb-attest-withdrawal [route] [withdrawal-id-hex32] [authorize|executed|not-executed]",
		Short: "Attest a withdrawal: authorise it, confirm its release (--dst-tx-ref) or that it did not execute (--reason)",
		Args:  cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			subject, err := types.ParseHex32(args[1])
			if err != nil {
				return err
			}
			msg := &types.MsgQCBAttest{Attestor: clientCtx.GetFromAddress().String(), Route: args[0], Subject: types.FormatHex32(subject)}
			var body []byte
			switch args[2] {
			case "authorize":
				msg.Kind = types.QCBAttestWithdrawalAuthorize
			case "executed":
				msg.Kind = types.QCBAttestWithdrawalExecuted
				msg.DstTxRef, _ = cmd.Flags().GetString(flagQCBDstTxRef)
				ref, err := types.ParseHexBytes(msg.DstTxRef)
				if err != nil {
					return err
				}
				h := types.Keccak256(ref)
				body = h[:]
			case "not-executed":
				msg.Kind = types.QCBAttestWithdrawalNotExecuted
				switch reason, _ := cmd.Flags().GetString(flagQCBReason); reason {
				case "expired":
					msg.Reason = types.QCBReasonExpired
				case "cancelled":
					msg.Reason = types.QCBReasonCancelled
				default:
					return fmt.Errorf("--%s must be expired or cancelled", flagQCBReason)
				}
				body = []byte{byte(msg.Reason)}
			default:
				return fmt.Errorf("unknown attestation %q", args[2])
			}
			sig, err := qcbAttestSignature(cmd, clientCtx, types.QCBAttestationSignBytes(clientCtx.ChainID, msg.Kind, subject, body))
			if err != nil {
				return err
			}
			msg.PQCSignature = sig
			return qcbBroadcast(cmd, clientCtx, msg)
		},
	}
	cmd.Flags().String(flagQCBDstTxRef, "", "destination transaction (hex: 32-byte EVM hash or 64-byte Solana signature), for executed")
	cmd.Flags().String(flagQCBReason, "", "expired or cancelled, for not-executed")
	addQCBAttestFlags(cmd)
	return cmd
}

func cmdQCBWithdraw() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "qcb-withdraw [route] [token-hex32] [recipient-hex32] [amount]",
		Short: "Withdraw bridged tokens (or QOR as wQOR) to a counterparty; escrows amount + fee",
		Args:  cobra.ExactArgs(4),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			return qcbBroadcast(cmd, clientCtx, &types.MsgQCBWithdraw{Sender: clientCtx.GetFromAddress().String(),
				Route: args[0], Token: args[1], Recipient: args[2], Amount: args[3]})
		},
	}
	flags.AddTxFlagsToCmd(cmd)
	return cmd
}

func cmdQCBReleaseSignature() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "qcb-release-signature [withdrawal-id-hex32] [classical-signature-hex] [slh-dsa-signature-file]",
		Short: "Publish a committee member's classical (secp256k1 r||s||v or ed25519) and SLH-DSA-SHA2-128s signatures over an authorised withdrawal",
		Long:  "The SLH-DSA signature file holds the 7856-byte signature, raw or as hex.",
		Args:  cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			classical, err := types.ParseHexBytes(args[1])
			if err != nil {
				return err
			}
			pq, err := readBytesFile(args[2])
			if err != nil {
				return err
			}
			return qcbBroadcast(cmd, clientCtx, &types.MsgQCBReleaseSignature{Signer: clientCtx.GetFromAddress().String(),
				Subject: args[0], Signature: classical, PQSignature: pq})
		},
	}
	flags.AddTxFlagsToCmd(cmd)
	return cmd
}

// readBytesFile reads raw bytes, or hex when the file is hex text.
func readBytesFile(path string) ([]byte, error) {
	bz, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if s := strings.TrimSpace(string(bz)); len(s) > 0 {
		if b, err := types.ParseHexBytes(s); err == nil {
			return b, nil
		}
	}
	return bz, nil
}

func cmdQCBSetRoute() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "qcb-set-route [route.json]",
		Short: "Set a QCB route (governance at once; the bridge admin after the 48 h timelock unless it only closes)",
		Long:  "route.json is a QCBRoute in proto JSON. Use --generate-only with the gov module address as --from for a proposal.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			var r types.QCBRoute
			if err := readProtoJSON(clientCtx, args[0], &r); err != nil {
				return err
			}
			return qcbBroadcast(cmd, clientCtx, &types.MsgQCBSetRoute{Authority: clientCtx.GetFromAddress().String(), Route: r})
		},
	}
	flags.AddTxFlagsToCmd(cmd)
	return cmd
}

func cmdQCBSetAsset() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "qcb-set-asset [asset.json]",
		Short: "Set a QCB asset and its caps (governance at once; the bridge admin after the timelock unless it only tightens)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			var a types.QCBAsset
			if err := readProtoJSON(clientCtx, args[0], &a); err != nil {
				return err
			}
			return qcbBroadcast(cmd, clientCtx, &types.MsgQCBSetAsset{Authority: clientCtx.GetFromAddress().String(), Asset: a})
		},
	}
	flags.AddTxFlagsToCmd(cmd)
	return cmd
}

func cmdQCBSetParams() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "qcb-set-params [params.json]",
		Short: "Set the QCB params (governance only)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			var p types.QCBParams
			if err := readProtoJSON(clientCtx, args[0], &p); err != nil {
				return err
			}
			return qcbBroadcast(cmd, clientCtx, &types.MsgQCBSetParams{Authority: clientCtx.GetFromAddress().String(), Params: p})
		},
	}
	flags.AddTxFlagsToCmd(cmd)
	return cmd
}

func cmdQCBCancelChange() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "qcb-cancel-change [change-id]",
		Short: "Cancel a queued admin change (governance, bridge admin or a guardian of its route)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			id, err := strconv.ParseUint(args[0], 10, 64)
			if err != nil {
				return err
			}
			return qcbBroadcast(cmd, clientCtx, &types.MsgQCBCancelPendingChange{Signer: clientCtx.GetFromAddress().String(), ChangeId: id})
		},
	}
	flags.AddTxFlagsToCmd(cmd)
	return cmd
}

func cmdQCBGuardian() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "qcb-guardian [route] [pause|close_deposits|close_withdrawals|challenge] [deposit-id-hex32 for challenge]",
		Short: "A guardian's stop-only action on a route",
		Args:  cobra.RangeArgs(2, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			msg := &types.MsgQCBGuardianAction{Guardian: clientCtx.GetFromAddress().String(), Route: args[0], Action: args[1]}
			if len(args) == 3 {
				msg.Subject = args[2]
			}
			return qcbBroadcast(cmd, clientCtx, msg)
		},
	}
	flags.AddTxFlagsToCmd(cmd)
	return cmd
}

func cmdQCBResolveChallenge() *cobra.Command { // --new-recipient redirects an undeliverable deposit
	cmd := &cobra.Command{
		Use:   "qcb-resolve-challenge [deposit-id-hex32] [approve|reject]",
		Short: "Release or reject a challenged deposit (governance only)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			if args[1] != "approve" && args[1] != "reject" {
				return fmt.Errorf("approve or reject")
			}
			nr, _ := cmd.Flags().GetString("new-recipient")
			return qcbBroadcast(cmd, clientCtx, &types.MsgQCBResolveChallenge{Authority: clientCtx.GetFromAddress().String(),
				Subject: args[0], Approve: args[1] == "approve", NewRecipient: nr})
		},
	}
	cmd.Flags().String("new-recipient", "", "hex32 recipient for an undeliverable deposit (with approve)")
	flags.AddTxFlagsToCmd(cmd)
	return cmd
}

func cmdQCBProveDeposit() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "qcb-prove-deposit [route] [deposit-id-hex32] [proof.json]",
		Short: "Prove an Ethereum deposit against the light client (QCB-WIRE-SPEC 2.6)",
		Args:  cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			bz, err := os.ReadFile(args[2])
			if err != nil {
				return err
			}
			return qcbBroadcast(cmd, clientCtx, &types.MsgQCBProveDeposit{Submitter: clientCtx.GetFromAddress().String(),
				Route: args[0], Subject: args[1], Proof: bz})
		},
	}
	flags.AddTxFlagsToCmd(cmd)
	return cmd
}

func cmdQCBEthBootstrap() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "qcb-eth-bootstrap [bootstrap.json]",
		Short: "Install the Ethereum light client from a trusted checkpoint (governance only; QCB-WIRE-SPEC 2.6)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			bz, err := os.ReadFile(args[0])
			if err != nil {
				return err
			}
			return qcbBroadcast(cmd, clientCtx, &types.MsgQCBEthBootstrap{Authority: clientCtx.GetFromAddress().String(), Bootstrap: bz})
		},
	}
	flags.AddTxFlagsToCmd(cmd)
	return cmd
}

func readProtoJSON(clientCtx client.Context, path string, into interface {
	Reset()
	String() string
	ProtoMessage()
}) error {
	bz, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return clientCtx.Codec.UnmarshalJSON(bz, into)
}

func cmdQCBCancelWithdrawal() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "qcb-cancel-withdrawal [withdrawal-id-hex32]",
		Short: "Ask to cancel a withdrawal no committee member has signed yet (its sender or a route guardian)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			return qcbBroadcast(cmd, clientCtx, &types.MsgQCBCancelWithdrawal{Signer: clientCtx.GetFromAddress().String(), Subject: args[0]})
		},
	}
	flags.AddTxFlagsToCmd(cmd)
	return cmd
}

func cmdQCBProveNotReleased() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "qcb-prove-not-released [route] [withdrawal-id-hex32] [proof.json]",
		Short: "Prove from the Ethereum light client that the vault never released a withdrawal (QCB-WIRE-SPEC 3.9)",
		Args:  cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			bz, err := os.ReadFile(args[2])
			if err != nil {
				return err
			}
			return qcbBroadcast(cmd, clientCtx, &types.MsgQCBProveNotReleased{Submitter: clientCtx.GetFromAddress().String(),
				Route: args[0], Subject: args[1], Proof: bz})
		},
	}
	flags.AddTxFlagsToCmd(cmd)
	return cmd
}

func cmdQCBFinaliseDeposit() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "qcb-finalise-deposit [route] [deposit-id-hex32] [digest-hex32]",
		Short: "Recount a deposit payload's votes against the current attestors and complete it if they reach the quorum",
		Args:  cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			return qcbBroadcast(cmd, clientCtx, &types.MsgQCBFinaliseDeposit{Submitter: clientCtx.GetFromAddress().String(),
				Route: args[0], Subject: args[1], Digest: args[2]})
		},
	}
	flags.AddTxFlagsToCmd(cmd)
	return cmd
}

func cmdQCBSweepFees() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "qcb-sweep-fees [route] [token-hex32] [fee_collector|community_pool]",
		Short: "Move an asset's accrued fees to the fee collector or the community pool (governance only; use in a proposal)",
		Args:  cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientTxContext(cmd)
			if err != nil {
				return err
			}
			return qcbBroadcast(cmd, clientCtx, &types.MsgQCBSweepFees{Authority: clientCtx.GetFromAddress().String(),
				Route: args[0], Token: args[1], Destination: args[2]})
		},
	}
	flags.AddTxFlagsToCmd(cmd)
	return cmd
}
