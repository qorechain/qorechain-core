package cli

import (
	"github.com/spf13/cobra"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"

	"github.com/qorechain/qorechain-core/x/crossvm/types"
)

// GetQueryCmd returns the CLI query commands for the crossvm module.
func GetQueryCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:                        types.ModuleName,
		Short:                      "Querying commands for the crossvm module",
		SuggestionsMinimumDistance: 2,
		RunE:                       client.ValidateCmd,
	}

	cmd.AddCommand(
		CmdQueryParams(),
		CmdQueryPending(),
		CmdQueryMessage(),
		CmdQueryBridgeSVMProgram(),
	)

	return cmd
}

// CmdQueryParams queries the crossvm module parameters.
func CmdQueryParams() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "params",
		Short: "Query crossvm module parameters",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientQueryContext(cmd)
			if err != nil {
				return err
			}
			qc := types.NewQueryClient(clientCtx)
			res, err := qc.Params(cmd.Context(), &types.QueryParamsRequest{})
			if err != nil {
				return err
			}
			return clientCtx.PrintProto(res)
		},
	}
	flags.AddQueryFlagsToCmd(cmd)
	return cmd
}

// CmdQueryPending queries the cross-VM message queue.
func CmdQueryPending() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "pending",
		Short: "List pending cross-VM messages (the queue)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientQueryContext(cmd)
			if err != nil {
				return err
			}
			qc := types.NewQueryClient(clientCtx)
			res, err := qc.PendingMessages(cmd.Context(), &types.QueryPendingMessagesRequest{})
			if err != nil {
				return err
			}
			return clientCtx.PrintProto(res)
		},
	}
	flags.AddQueryFlagsToCmd(cmd)
	return cmd
}

// CmdQueryMessage queries a single cross-VM message by id.
func CmdQueryMessage() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "message [id]",
		Short: "Query a single cross-VM message by id",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientQueryContext(cmd)
			if err != nil {
				return err
			}
			qc := types.NewQueryClient(clientCtx)
			res, err := qc.Message(cmd.Context(), &types.QueryMessageRequest{Id: args[0]})
			if err != nil {
				return err
			}
			return clientCtx.PrintProto(res)
		},
	}
	flags.AddQueryFlagsToCmd(cmd)
	return cmd
}

// CmdQueryBridgeSVMProgram queries what an allowlist proposal needs for an
// SVM program: its code hash and last deploy slot (a pin), its upgrade
// authority, and whether it may be listed unpinned (v3.2.10).
func CmdQueryBridgeSVMProgram() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "bridge-svm-program [program-base58]",
		Short: "Query the pin (code hash, deploy slot) of an SVM program for the EVM bridge allowlist",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			clientCtx, err := client.GetClientQueryContext(cmd)
			if err != nil {
				return err
			}
			qc := types.NewQueryClient(clientCtx)
			res, err := qc.BridgeSVMProgram(cmd.Context(), &types.QueryBridgeSVMProgramRequest{Program: args[0]})
			if err != nil {
				return err
			}
			return clientCtx.PrintProto(res)
		},
	}
	flags.AddQueryFlagsToCmd(cmd)
	return cmd
}
