package keeper

import (
	"bytes"

	storetypes "cosmossdk.io/store/types"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/lightnode/types"
)

// HeartbeatCursorEnabled reports whether lightnode-heartbeat-cursor is on. Wired by the app; unwired means off, and every block
// checks every node, as before.
var HeartbeatCursorEnabled func(ctx sdk.Context) bool

func heartbeatCursorOn(ctx sdk.Context) bool {
	return HeartbeatCursorEnabled != nil && HeartbeatCursorEnabled(ctx)
}

// MaxHeartbeatChecksPerBlock bounds the nodes the heartbeat grace check
// decodes in one block from lightnode-heartbeat-cursor. Each costs a JSON
// decode and possibly a write and an event, none of it metered. While a chain
// has no more nodes than this, every node is checked every block, as before
// the switch, and no cursor is stored.
const MaxHeartbeatChecksPerBlock = 1000

// checkHeartbeatGraceBounded checks up to MaxHeartbeatChecksPerBlock nodes,
// starting at the stored cursor and wrapping to the first node; when the round
// reaches the cursor again the cursor is cleared, otherwise it is left at the
// next node to check (the pattern of x/amm endBlockBounded).
//
// SAME RESULTS. A node is marked inactive by the rule of checkHeartbeatGrace.
// With more nodes than the bound, an overdue node is marked at most
// ceil(nodes / bound) - 1 blocks later than it would be by the full walk. The
// reward distribution blocks (height % 100 == 0) run the full walk instead
// (EndBlocker), so the active set DistributeRewards pays is exactly the one it
// paid before the switch. A heartbeat in between reactivates nothing here:
// only the heartbeat handler changes a node back.
func (k Keeper) checkHeartbeatGraceBounded(ctx sdk.Context, params types.Params, blockHeight int64) {
	store := ctx.KVStore(k.storeKey)
	start := store.Get(types.HeartbeatCursorKey)
	if start != nil && !bytes.HasPrefix(start, types.LightNodePrefix) {
		start = nil
	}
	end := storetypes.PrefixEndBytes(types.LightNodePrefix)

	stats := k.GetStats(ctx)
	statsUpdated := false
	processed := 0
	visit := func(from, to []byte) []byte {
		it := store.Iterator(from, to)
		defer it.Close()
		for ; it.Valid(); it.Next() {
			if processed == MaxHeartbeatChecksPerBlock {
				return append([]byte{}, it.Key()...)
			}
			if markIfOverdue(ctx, store, it.Key(), it.Value(), params, blockHeight, &stats) {
				statsUpdated = true
			}
			processed++
		}
		return nil
	}

	first := start
	if first == nil {
		first = types.LightNodePrefix
	}
	next := visit(first, end)
	if next == nil && start != nil {
		next = visit(types.LightNodePrefix, start)
	}

	if next != nil {
		store.Set(types.HeartbeatCursorKey, next)
	} else if start != nil {
		store.Delete(types.HeartbeatCursorKey)
	}

	if statsUpdated {
		if err := k.SetStats(ctx, stats); err != nil {
			k.logger.Warn("failed to update stats after heartbeat grace check", "error", err)
		}
	}
}
