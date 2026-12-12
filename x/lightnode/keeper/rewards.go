package keeper

import (
	"fmt"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/lightnode/types"
)

// DistributeRewards distributes rewards among active light nodes proportionally
// based on delegated stake weighted by uptime factor.
//
// The amount is capped at what the module account can actually back — balance
// less the reserved pool less rewards already credited but unclaimed — so the
// module can never credit more than it is able to pay out, whatever the caller
// asks for.
//
// Each node's share is additionally bounded by max_reward_per_block_per_node
// over the blocks since the last settlement, scaled by its uptime. Without that
// bound the payout tracks the pot rather than the work: the fee split pays the
// module a fixed slice of every epoch's emission whatever the participation, so
// a single operator would collect the entire slice. The bound caps the
// proportional split without replacing it - once enough operators join that a
// proportional share falls below the bound, stake-weighted distribution resumes
// on its own.
//
// This is a settlement, not a transfer: whatever is distributable and goes
// unearned is swept into the reserved pool rather than left to accumulate. After
// a run nothing is distributable, so no pot can rebuild for a later arrival.
func (k Keeper) DistributeRewards(ctx sdk.Context, totalBlockRewards math.Int) error {
	if totalBlockRewards.IsNil() || !totalBlockRewards.IsPositive() {
		return nil
	}
	// From lightnode-reward-streaming the unpaid part stays in the pool, up to
	// a buffer, instead of being swept (streaming.go). Below it, the
	// settlement below, unchanged.
	if RewardStreamingEnabled != nil && RewardStreamingEnabled(ctx) {
		return k.distributeStreaming(ctx, totalBlockRewards)
	}

	available := k.DistributableRewards(ctx)
	if totalBlockRewards.GT(available) {
		totalBlockRewards = available
	}
	if !totalBlockRewards.IsPositive() {
		return nil
	}

	pool := k.GetRewardPool(ctx)
	elapsed := ctx.BlockHeight() - pool.LastDistributionHeight
	if elapsed <= 0 {
		// No blocks have passed, so nothing has been earned. Return without
		// settling: sweeping here would reserve an accrual nobody had a chance
		// to earn yet.
		return nil
	}

	params := k.GetParams(ctx)
	activeNodes := k.GetLightNodesByStatus(ctx, string(types.NodeStatusActive))

	if len(activeNodes) == 0 {
		k.settleDistribution(ctx, math.ZeroInt(), available)
		return nil
	}

	// Calculate total weight = sum(delegated_stake * uptime_factor) for eligible nodes
	type nodeWeight struct {
		info   types.LightNodeInfo
		weight math.LegacyDec
		uptime math.LegacyDec
	}

	eligible := make([]nodeWeight, 0, len(activeNodes))
	totalWeight := math.LegacyZeroDec()

	for _, node := range activeNodes {
		// Use the operator's REAL bonded stake from the staking keeper, not the
		// self-reported DelegatedStake field (which is advisory only).
		stake := k.GetOperatorStake(ctx, node.Address)

		// Must meet minimum delegated stake
		if stake.LT(params.MinDelegatedStake) {
			continue
		}

		// Calculate uptime factor = TotalHeartbeats / ExpectedHeartbeats (capped at 1.0)
		uptimeFactor := math.LegacyOneDec()
		if node.ExpectedHeartbeats > 0 {
			uptimeFactor = math.LegacyNewDec(int64(node.TotalHeartbeats)).Quo(
				math.LegacyNewDec(int64(node.ExpectedHeartbeats)),
			)
			if uptimeFactor.GT(math.LegacyOneDec()) {
				uptimeFactor = math.LegacyOneDec()
			}
		}

		// Must meet minimum uptime
		if uptimeFactor.LT(params.MinUptimeForRewards) {
			continue
		}

		// weight = delegated_stake * uptime_factor
		w := math.LegacyNewDecFromInt(stake).Mul(uptimeFactor)
		eligible = append(eligible, nodeWeight{info: node, weight: w, uptime: uptimeFactor})
		totalWeight = totalWeight.Add(w)
	}

	if len(eligible) == 0 || totalWeight.IsZero() {
		k.settleDistribution(ctx, math.ZeroInt(), available)
		return nil
	}

	// Distribute rewards proportionally
	stats := k.GetStats(ctx)
	distributed := math.ZeroInt()

	for _, nw := range eligible {
		// share = weight / totalWeight * totalBlockRewards, bounded by what one
		// node may be credited over the blocks elapsed.
		share := nw.weight.Quo(totalWeight).MulInt(totalBlockRewards).TruncateInt()
		if bound := k.nodeBound(ctx, params, pool, nw.info, elapsed, nw.uptime); share.GT(bound) {
			share = bound
		}
		if !share.IsPositive() {
			continue
		}

		// Add to accumulated rewards
		accumulated, ok := math.NewIntFromString(nw.info.AccumulatedRewards)
		if !ok {
			accumulated = math.ZeroInt()
		}
		accumulated = accumulated.Add(share)
		nw.info.AccumulatedRewards = accumulated.String()

		if err := k.setLightNode(ctx, nw.info); err != nil {
			k.logger.Warn("failed to update node rewards", "address", nw.info.Address, "error", err)
			continue
		}

		distributed = distributed.Add(share)
	}

	// Everything credited is now owed to operators; everything distributable that
	// went unearned is reserved rather than left to pile up.
	k.settleDistribution(ctx, distributed, available)

	// Update stats
	stats.TotalRewards = stats.TotalRewards.Add(distributed)
	stats.LastRewardHeight = ctx.BlockHeight()
	if err := k.SetStats(ctx, stats); err != nil {
		return err
	}

	if distributed.IsPositive() {
		ctx.EventManager().EmitEvent(
			sdk.NewEvent(
				types.EventTypeLightNodeRewardDistribution,
				sdk.NewAttribute(types.AttributeKeyRewardAmount, distributed.String()),
				sdk.NewAttribute(types.AttributeKeyBlockHeight, fmt.Sprintf("%d", ctx.BlockHeight())),
			),
		)
	}

	return nil
}

// GetAccumulatedRewards returns the accumulated rewards for a light node.
func (k Keeper) GetAccumulatedRewards(ctx sdk.Context, address string) math.Int {
	info, found := k.GetLightNode(ctx, address)
	if !found {
		return math.ZeroInt()
	}
	accumulated, ok := math.NewIntFromString(info.AccumulatedRewards)
	if !ok {
		return math.ZeroInt()
	}
	return accumulated
}

// ClaimRewards claims accumulated rewards for a light node, sending coins
// from the module account to the node operator.
func (k Keeper) ClaimRewards(ctx sdk.Context, address string) (math.Int, error) {
	addr, err := sdk.AccAddressFromBech32(address)
	if err != nil {
		return math.ZeroInt(), fmt.Errorf("invalid address: %w", err)
	}

	info, found := k.GetLightNode(ctx, address)
	if !found {
		return math.ZeroInt(), types.ErrNotRegistered
	}

	accumulated, ok := math.NewIntFromString(info.AccumulatedRewards)
	if !ok || !accumulated.IsPositive() {
		return math.ZeroInt(), types.ErrNotEligibleForReward
	}

	// Send coins from module account to operator
	coins := sdk.NewCoins(sdk.NewCoin("uqor", accumulated))
	if err := k.bankKeeper.SendCoinsFromModuleToAccount(ctx, types.ModuleName, addr, coins); err != nil {
		return math.ZeroInt(), fmt.Errorf("failed to send reward coins: %w", err)
	}

	// Zero out accumulated rewards
	info.AccumulatedRewards = math.ZeroInt().String()
	if err := k.setLightNode(ctx, info); err != nil {
		return math.ZeroInt(), err
	}

	// The liability is settled: the coins have left the module account.
	k.addOutstanding(ctx, accumulated.Neg())

	// Emit event
	ctx.EventManager().EmitEvent(
		sdk.NewEvent(
			types.EventTypeLightNodeClaimRewards,
			sdk.NewAttribute(types.AttributeKeyAddress, address),
			sdk.NewAttribute(types.AttributeKeyRewardAmount, accumulated.String()),
		),
	)

	k.logger.Info("light node rewards claimed",
		"address", address,
		"amount", accumulated.String(),
	)

	return accumulated, nil
}
