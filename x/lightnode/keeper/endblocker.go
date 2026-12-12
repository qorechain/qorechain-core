package keeper

import (
	"encoding/json"
	"fmt"

	storetypes "cosmossdk.io/store/types"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/lightnode/types"
)

// EndBlocker runs end-of-block logic for the lightnode module.
// It checks heartbeat grace periods and distributes accumulated rewards.
func (k Keeper) EndBlocker(ctx sdk.Context) error {
	params := k.GetParams(ctx)
	blockHeight := ctx.BlockHeight()

	// 1. Check heartbeat grace: mark inactive nodes that missed heartbeats.
	// From lightnode-heartbeat-cursor at most MaxHeartbeatChecksPerBlock nodes
	// are checked per block, round robin, except on the reward distribution
	// blocks, which check every node first as before (heartbeat_cursor.go).
	if heartbeatCursorOn(ctx) && blockHeight%100 != 0 {
		k.checkHeartbeatGraceBounded(ctx, params, blockHeight)
	} else {
		k.checkHeartbeatGrace(ctx, params, blockHeight)
	}

	// 2. Reward accounting stays dormant until the module account's split has
	// been established, which happens exactly once, in the coordinated upgrade
	// handler (app/upgrades.go), at a height fixed by the governance plan.
	//
	// It deliberately does NOT happen "on the first block this binary executes".
	// That would make a state write depend on when a process started rather than
	// on chain state: two validators swapping binaries a block apart would snapshot
	// different balances, and any node replaying history - from the published
	// archive, or from a state-sync snapshot older than the upgrade - would write
	// the record at its own first height. Different state, different app hash,
	// fork. Below the upgrade height this code must write nothing at all, which
	// it does: no record, no distribution.
	pool := k.GetRewardPool(ctx)
	if !pool.Initialized {
		return nil
	}

	// 3. Distribute the rewards that have accrued since the last run.
	// Performance: only distribute rewards every 100 blocks to avoid O(N) scan per block.
	//
	// The amount handed out is deliberately NOT the module account balance. That
	// balance also holds the reserved pool and rewards already credited but not
	// yet claimed; paying it out in full would credit the same coins on every run
	// and give the whole accumulated pool to whoever happened to register first.
	if blockHeight%100 == 0 {
		if accrued := k.DistributableRewards(ctx); accrued.IsPositive() {
			if err := k.DistributeRewards(ctx, accrued); err != nil {
				k.logger.Warn("failed to distribute lightnode rewards", "error", err)
			}
		}
	}

	return nil
}

// checkHeartbeatGrace iterates all active nodes and marks them inactive
// if they have missed heartbeats beyond the grace period.
func (k Keeper) checkHeartbeatGrace(ctx sdk.Context, params types.Params, blockHeight int64) {
	store := ctx.KVStore(k.storeKey)
	iter := storetypes.KVStorePrefixIterator(store, types.LightNodePrefix)
	defer iter.Close()

	statsUpdated := false
	stats := k.GetStats(ctx)

	for ; iter.Valid(); iter.Next() {
		if markIfOverdue(ctx, store, iter.Key(), iter.Value(), params, blockHeight, &stats) {
			statsUpdated = true
		}
	}

	if statsUpdated {
		if err := k.SetStats(ctx, stats); err != nil {
			k.logger.Warn("failed to update stats after heartbeat grace check", "error", err)
		}
	}
}

// markIfOverdue marks the node stored at key inactive when it is active and
// its last heartbeat (or its registration) is older than the heartbeat
// interval plus the grace period, and reports whether it lowered the stats'
// active count.
func markIfOverdue(ctx sdk.Context, store storetypes.KVStore, key, value []byte, params types.Params,
	blockHeight int64, stats *types.LightNodeStats,
) bool {
	var info types.LightNodeInfo
	if err := json.Unmarshal(value, &info); err != nil {
		return false
	}

	if info.Status != types.NodeStatusActive {
		return false
	}

	// Check if heartbeat is overdue beyond grace period
	deadline := params.HeartbeatInterval + params.HeartbeatGracePeriod
	lastBeat := info.LastHeartbeat
	if lastBeat == 0 {
		lastBeat = info.RegisteredAt
	}

	if blockHeight-lastBeat <= deadline {
		return false
	}

	// Mark inactive
	info.Status = types.NodeStatusInactive
	updated, err := json.Marshal(info)
	if err != nil {
		return false
	}
	store.Set(key, updated)

	lowered := false
	if stats.TotalActive > 0 {
		stats.TotalActive--
		lowered = true
	}

	ctx.EventManager().EmitEvent(
		sdk.NewEvent(
			types.EventTypeLightNodeStatusChange,
			sdk.NewAttribute(types.AttributeKeyAddress, info.Address),
			sdk.NewAttribute(types.AttributeKeyStatus, string(types.NodeStatusInactive)),
			sdk.NewAttribute(types.AttributeKeyBlockHeight, fmt.Sprintf("%d", blockHeight)),
		),
	)
	return lowered
}
