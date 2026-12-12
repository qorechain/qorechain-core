package cli

import (
	"context"
	"fmt"
	"io"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum/common"

	"github.com/cosmos/cosmos-sdk/client"
	evmtypes "github.com/cosmos/evm/x/vm/types"
)

// An allowed target that names a precompile address no precompile is active
// at (the staking and distribution precompiles 0x...0800 and 0x...0801 are
// inactive on both networks) is admitted by the window, and every call to it
// succeeds as a call to an empty account: it costs gas and does nothing (R1,
// . open-evm-window refuses such a target before
// broadcasting, unless --allow-inactive-precompiles is given (to open a
// window ahead of an activation governance has scheduled).

const flagAllowInactivePrecompiles = "allow-inactive-precompiles"

// precompileRangeLow and precompileRangeHigh bound the addresses checked: the
// cosmos/evm standard precompiles (0x0800-0x0806) and QoreChain's own
// (0x0901, 0x0a01, 0x0a02, 0x0C01) all sit in 0x0100-0xffff. The Ethereum
// precompiles (0x01-0x11) are always present and are not checked.
var (
	precompileRangeLow  = big.NewInt(0x0100)
	precompileRangeHigh = big.NewInt(0xffff)
)

func isPrecompileRangeAddress(a common.Address) bool {
	v := new(big.Int).SetBytes(a.Bytes())
	return v.Cmp(precompileRangeLow) >= 0 && v.Cmp(precompileRangeHigh) <= 0
}

// inactivePrecompileTargets returns the targets that name an address in the
// precompile range not listed in active (the EVM module's
// active_static_precompiles), in the order given.
func inactivePrecompileTargets(targets, active []string) []string {
	on := make(map[common.Address]bool, len(active))
	for _, a := range active {
		if common.IsHexAddress(a) {
			on[common.HexToAddress(a)] = true
		}
	}
	var out []string
	for _, t := range targets {
		t = strings.TrimSpace(t)
		if !common.IsHexAddress(t) {
			continue // msg.Validate reports malformed targets
		}
		a := common.HexToAddress(t)
		if isPrecompileRangeAddress(a) && !on[a] {
			out = append(out, t)
		}
	}
	return out
}

// checkPrecompileTargets asks the node for the active precompiles and refuses
// targets that name an inactive one. Without a node to ask (--offline, or a
// query error) it only warns.
func checkPrecompileTargets(ctx context.Context, clientCtx client.Context, targets []string, warn io.Writer) error {
	var candidates []string
	for _, t := range targets {
		if common.IsHexAddress(strings.TrimSpace(t)) && isPrecompileRangeAddress(common.HexToAddress(strings.TrimSpace(t))) {
			candidates = append(candidates, t)
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	if clientCtx.Offline {
		fmt.Fprintf(warn, "warning: cannot check that the precompile targets %s are active (offline); a call to an inactive precompile succeeds and does nothing\n", strings.Join(candidates, ","))
		return nil
	}
	res, err := evmtypes.NewQueryClient(clientCtx).Params(ctx, &evmtypes.QueryParamsRequest{})
	if err != nil {
		fmt.Fprintf(warn, "warning: cannot check that the precompile targets %s are active (%v); a call to an inactive precompile succeeds and does nothing\n", strings.Join(candidates, ","), err)
		return nil
	}
	if bad := inactivePrecompileTargets(candidates, res.Params.ActiveStaticPrecompiles); len(bad) > 0 {
		return fmt.Errorf("--allowed-targets names %s, where no precompile is active on this chain (active: %v): "+
			"every call to it would succeed and do nothing; drop it, or pass --%s to open the window ahead of an activation",
			strings.Join(bad, ","), res.Params.ActiveStaticPrecompiles, flagAllowInactivePrecompiles)
	}
	return nil
}
