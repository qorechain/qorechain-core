package app

import (
	"strconv"

	sdk "github.com/cosmos/cosmos-sdk/types"

	wasmkeeper "github.com/CosmWasm/wasmd/x/wasm/keeper"
	wasmtypes "github.com/CosmWasm/wasmd/x/wasm/types"
)

// EventTypeWasmWindowContract is emitted once per contract that a
// non-governance account instantiated, after the v3.2.5 plan height, from a
// code governance did not store. The v3.2.5 step closed every such code, so
// a contract like that was created while its code had been reopened by its
// creator. The v3.2.9 handler re-closes the code; the
// contract stays, and the event names it for governance (which can migrate
// any contract to a reviewed inert code). Nothing is changed.
const EventTypeWasmWindowContract = "wasm_v329_window_contract"

// reportWasmWindowContracts emits EventTypeWasmWindowContract for every
// contract described above. reclosed holds the codes the v3.2.9 step has
// just closed (attribute code_reclosed); a code reopened and narrowed again
// before the plan height is reported too. v325Height is the v3.2.5 done
// height (0 when unknown: then every non-governance contract on such a code
// is reported). It reads state only and writes nothing.
func reportWasmWindowContracts(ctx sdk.Context, k *wasmkeeper.Keeper, v325Height int64, reclosed map[uint64]bool) int {
	authority := k.GetAuthority()
	var codes []uint64
	k.IterateCodeInfos(ctx, func(codeID uint64, info wasmtypes.CodeInfo) bool {
		if info.Creator != authority {
			codes = append(codes, codeID)
		}
		return false
	})
	n := 0
	for _, codeID := range codes {
		k.IterateContractsByCode(ctx, codeID, func(addr sdk.AccAddress) bool {
			info := k.GetContractInfo(ctx, addr)
			if info == nil || info.Creator == authority {
				return false
			}
			var created int64
			if info.Created != nil {
				created = int64(info.Created.BlockHeight) //nolint:gosec // a block height
			}
			if v325Height > 0 && created <= v325Height {
				return false
			}
			n++
			ctx.EventManager().EmitEvent(sdk.NewEvent(EventTypeWasmWindowContract,
				sdk.NewAttribute(wasmtypes.AttributeKeyContractAddr, addr.String()),
				sdk.NewAttribute(wasmtypes.AttributeKeyCodeID, strconv.FormatUint(codeID, 10)),
				sdk.NewAttribute("creator", info.Creator),
				sdk.NewAttribute("created_height", strconv.FormatInt(created, 10)),
				sdk.NewAttribute("code_reclosed", strconv.FormatBool(reclosed[codeID])),
			))
			return false
		})
	}
	return n
}
