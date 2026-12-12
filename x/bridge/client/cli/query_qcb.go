package cli

import (
	"github.com/spf13/cobra"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	gogoproto "github.com/cosmos/gogoproto/proto"

	"github.com/qorechain/qorechain-core/x/bridge/types"
)

// QCB (v3.2.9) query commands.

func qcbQueryCommands() []*cobra.Command {
	q := func(use, short string, args cobra.PositionalArgs, run func(types.QueryClient, *cobra.Command, []string) (gogoproto.Message, error)) *cobra.Command {
		cmd := &cobra.Command{
			Use: use, Short: short, Args: args,
			RunE: func(cmd *cobra.Command, a []string) error {
				clientCtx, err := client.GetClientQueryContext(cmd)
				if err != nil {
					return err
				}
				res, err := run(types.NewQueryClient(clientCtx), cmd, a)
				if err != nil {
					return err
				}
				return clientCtx.PrintProto(res)
			},
		}
		flags.AddQueryFlagsToCmd(cmd)
		return cmd
	}
	withdrawals := q("qcb-withdrawals [route]", "List a route's QCB withdrawals in nonce order (--status, --start-nonce, --limit)", cobra.ExactArgs(1),
		func(c types.QueryClient, cmd *cobra.Command, a []string) (gogoproto.Message, error) {
			st, _ := cmd.Flags().GetString("status")
			start, _ := cmd.Flags().GetUint64("start-nonce")
			limit, _ := cmd.Flags().GetUint32("limit")
			return c.QCBWithdrawals(cmd.Context(), &types.QueryQCBWithdrawalsRequest{Route: a[0], Status: st, StartNonce: start, Limit: limit})
		})
	withdrawals.Flags().String("status", "", "only this status (pending, authorized, signed, executed, refunded)")
	withdrawals.Flags().Uint64("start-nonce", 0, "first nonce to list")
	withdrawals.Flags().Uint32("limit", 50, "page size (max 200)")
	return []*cobra.Command{
		q("qcb-params", "Show the QCB params", cobra.NoArgs, func(c types.QueryClient, cmd *cobra.Command, _ []string) (gogoproto.Message, error) {
			return c.QCBParams(cmd.Context(), &types.QueryQCBParamsRequest{})
		}),
		q("qcb-routes", "List the QCB routes", cobra.NoArgs, func(c types.QueryClient, cmd *cobra.Command, _ []string) (gogoproto.Message, error) {
			return c.QCBRoutes(cmd.Context(), &types.QueryQCBRoutesRequest{})
		}),
		q("qcb-assets [route]", "List a route's assets and their accounting", cobra.ExactArgs(1), func(c types.QueryClient, cmd *cobra.Command, a []string) (gogoproto.Message, error) {
			return c.QCBAssets(cmd.Context(), &types.QueryQCBAssetsRequest{Route: a[0]})
		}),
		q("qcb-deposit [deposit-id-hex32]", "Show a QCB deposit record", cobra.ExactArgs(1), func(c types.QueryClient, cmd *cobra.Command, a []string) (gogoproto.Message, error) {
			return c.QCBDeposit(cmd.Context(), &types.QueryQCBDepositRequest{Id: a[0]})
		}),
		q("qcb-withdrawal [withdrawal-id-hex32]", "Show a QCB withdrawal record, release signatures included", cobra.ExactArgs(1), func(c types.QueryClient, cmd *cobra.Command, a []string) (gogoproto.Message, error) {
			return c.QCBWithdrawal(cmd.Context(), &types.QueryQCBWithdrawalRequest{Id: a[0]})
		}),
		withdrawals,
		q("qcb-eth-light-client", "Show the Ethereum light client: finalized header, period, fork schedule and the stored finalized headers", cobra.NoArgs, func(c types.QueryClient, cmd *cobra.Command, _ []string) (gogoproto.Message, error) {
			return c.QCBEthLightClient(cmd.Context(), &types.QueryQCBEthLightClientRequest{})
		}),
		q("qcb-pending-changes", "List bridge-admin changes waiting for their timelock", cobra.NoArgs, func(c types.QueryClient, cmd *cobra.Command, _ []string) (gogoproto.Message, error) {
			return c.QCBPendingChanges(cmd.Context(), &types.QueryQCBPendingChangesRequest{})
		}),
	}
}
