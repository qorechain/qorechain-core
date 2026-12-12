//go:build !full

package pqc

import sdk "github.com/cosmos/cosmos-sdk/types"

// withTxEVMGasBudget needs the per-transaction EVM gas budget of the network
// build's EVM module. The upstream module has none, so the context is returned
// unchanged.
func withTxEVMGasBudget(ctx sdk.Context, _ uint64) sdk.Context { return ctx }
