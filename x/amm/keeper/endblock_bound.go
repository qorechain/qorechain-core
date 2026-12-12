package keeper

import (
	"bytes"

	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
)

// EndBlockBoundEnabled: EndBlock refreshes at most MaxPoolsPerEndBlock pools
// per block, round-robin (feature amm-endblock-bound).
//
// Unlike the v3.2.2 AMM switches, nil means OFF: this one changes no funds,
// only how much unmetered work EndBlock does, so the historical behaviour is
// the safe default for a harness that does not wire it.
var EndBlockBoundEnabled func(ctx sdk.Context) bool

func endBlockBoundOn(ctx sdk.Context) bool {
	return EndBlockBoundEnabled != nil && EndBlockBoundEnabled(ctx)
}

// MaxPoolsPerEndBlock bounds the pools EndBlock decodes in one block. Each
// costs a JSON decode, a decimal EWMA step and possibly a write, none of it
// metered, and pool creation is permissionless (for a fee). While a chain has
// no more pools than this, every pool is refreshed every block, as before the
// switch, and no cursor is stored.
const MaxPoolsPerEndBlock = 100

// endBlockBounded refreshes up to MaxPoolsPerEndBlock pools, starting at the
// stored cursor and wrapping to the first pool. When the round reaches the
// cursor again (every pool done) the cursor is cleared; otherwise it is left
// at the next pool to refresh.
//
// With more pools than the bound, a pool's average moves once per round of
// ceil(pools / bound) blocks instead of once per block. WeightedAvgPrice is
// read by x/gasabstraction when a listed fee token is priced from a pool
// (price source amm_twap), where it is checked against the pool's spot price
// and bounded by the pool's own quote; a slower average only makes that check
// stricter. No such token is listed on either network.
func (k Keeper) endBlockBounded(ctx sdk.Context) error {
	st := k.store(ctx)
	start := st.Get(ammtypes.EndBlockCursorKey)
	if start != nil && !bytes.HasPrefix(start, ammtypes.PoolPrefix) {
		start = nil
	}
	end := storetypes.PrefixEndBytes(ammtypes.PoolPrefix)

	processed := 0
	guard := wapRangeGuardOn(ctx)
	// visit walks [from, to) and reports the key it stopped at when the
	// bound was reached, or nil when it ran to the end of the range.
	visit := func(from, to []byte) []byte {
		it := st.Iterator(from, to)
		defer it.Close()
		for ; it.Valid(); it.Next() {
			if processed == MaxPoolsPerEndBlock {
				return append([]byte{}, it.Key()...)
			}
			k.refreshPool(ctx, st, it.Value(), guard)
			processed++
		}
		return nil
	}

	first := start
	if first == nil {
		first = ammtypes.PoolPrefix
	}
	next := visit(first, end)
	if next == nil && start != nil {
		// Wrap: the pools before the cursor, up to (not including) it.
		next = visit(ammtypes.PoolPrefix, start)
	}

	if next != nil {
		st.Set(ammtypes.EndBlockCursorKey, next)
	} else if start != nil {
		st.Delete(ammtypes.EndBlockCursorKey)
	}
	return nil
}
