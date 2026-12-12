package cli

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// GetCmdQuerySVMWindow returns the command that shows an SVM-lane window, by
// account address or by the Solana key it binds.
func GetCmdQuerySVMWindow() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "svm-window [address | solana-pubkey]",
		Short: "Show an SVM-lane authorisation window and what remains of it",
		Long: `Show the post-quantum authorisation window of the SVM lane for an account
(bech32 address) or for the Solana key it binds (base58): the key, the scope
(allowed programs), the bounds and what remains of them (blocks, transactions,
value), whether the window was opened with the Solana key's proof, whether the
chain requires that proof, and whether the account still holds a usable
post-quantum key (the window acts only while it does).

Open one with 'tx pqc open-svm-window'.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientQueryContext(cmd)
			if err != nil {
				return err
			}
			q := types.NewQueryClient(clientCtx)
			var res *types.QuerySVMWindowResponse
			if isBech32Account(args[0]) {
				res, err = q.SVMWindow(cmd.Context(), &types.QuerySVMWindowRequest{Address: args[0]})
			} else {
				res, err = q.SVMWindowByKey(cmd.Context(), &types.QuerySVMWindowByKeyRequest{SvmPubkey: args[0]})
			}
			if err != nil {
				return err
			}
			return clientCtx.PrintProto(res)
		},
	}
	flags.AddQueryFlagsToCmd(cmd)
	return cmd
}

// GetCmdQuerySVMWindowKeyProof returns the command that shows what an
// svm_key_proof for a Solana key must sign: the key's window-proof nonce and,
// with the sender, the exact text.
func GetCmdQuerySVMWindowKeyProof() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "svm-window-key-proof [solana-pubkey] [sender]",
		Short: "Show the nonce and the exact text an SVM window key proof signs",
		Long: `Show what the Solana key's svm_key_proof (tx pqc open-svm-window) must sign:
the key's window-proof nonce (how many windows were opened with a proof for
it) and, given the sender (bech32), the exact UTF-8 sign bytes at this chain.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientQueryContext(cmd)
			if err != nil {
				return err
			}
			req := &types.QuerySVMWindowKeyProofRequest{SvmPubkey: args[0]}
			if len(args) > 1 {
				req.Sender = args[1]
			}
			res, err := types.NewQueryClient(clientCtx).SVMWindowKeyProof(cmd.Context(), req)
			if err != nil {
				return err
			}
			return clientCtx.PrintProto(res)
		},
	}
	flags.AddQueryFlagsToCmd(cmd)
	return cmd
}

// isBech32Account tells an account address (bech32, with a "1" separator and
// lower case) from a base58 Solana key, whose alphabet has no "0", "O", "I"
// or "l" but does contain upper case.
func isBech32Account(s string) bool {
	return strings.Contains(s, "1") && strings.ToLower(s) == s && len(s) >= 39
}
