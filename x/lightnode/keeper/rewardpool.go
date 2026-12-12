package keeper

import (
	"encoding/json"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/lightnode/types"
)

// GetRewardPool returns the module account's accounting split. A missing record
// reads back uninitialized, which is the signal to take the snapshot.
func (k Keeper) GetRewardPool(ctx sdk.Context) types.RewardPool {
	store := ctx.KVStore(k.storeKey)
	bz := store.Get(types.RewardPoolKey)
	if bz == nil {
		return types.RewardPool{}.Normalized()
	}
	var pool types.RewardPool
	if err := json.Unmarshal(bz, &pool); err != nil {
		k.logger.Error("failed to unmarshal lightnode reward pool", "error", err)
		return types.RewardPool{}.Normalized()
	}
	return pool.Normalized()
}

// storedRewardPool returns the record as stored, or nil when the chain has not
// established one, so an export reproduces the absence rather than inventing
// an uninitialised record.
func (k Keeper) storedRewardPool(ctx sdk.Context) *types.RewardPool {
	if ctx.KVStore(k.storeKey).Get(types.RewardPoolKey) == nil {
		return nil
	}
	pool := k.GetRewardPool(ctx)
	return &pool
}

// SetRewardPool stores the module account's accounting split.
func (k Keeper) SetRewardPool(ctx sdk.Context, pool types.RewardPool) error {
	pool = pool.Normalized()
	if err := pool.Validate(); err != nil {
		return err
	}
	bz, err := json.Marshal(pool)
	if err != nil {
		return err
	}
	ctx.KVStore(k.storeKey).Set(types.RewardPoolKey, bz)
	return nil
}

// ModuleBalance returns the uqor held by the lightnode module account.
func (k Keeper) ModuleBalance(ctx sdk.Context) math.Int {
	if k.bankKeeper == nil {
		return math.ZeroInt()
	}
	return k.bankKeeper.GetBalance(ctx, moduleAddress(), "uqor").Amount
}

// EnsureRewardPoolInitialized takes the one-off snapshot that separates the
// balance nobody has earned from the flow that is distributable from here on.
//
// A chain that has been running without this accounting has a module account
// full of fees that accrued while no node was eligible to consume them (mainnet:
// ~3.01M QOR at the time of writing, with zero registered nodes). Distributing
// that pile proportionally would hand it in its entirety to whichever operator
// registered first, turning a licensing decision into a race. It is reserved
// instead: excluded from distribution, and movable only by governance.
//
// Any rewards already credited to nodes are counted as outstanding liabilities
// in the same pass, so the snapshot is correct even if the chain did manage to
// credit somebody before this ran.
func (k Keeper) EnsureRewardPoolInitialized(ctx sdk.Context) types.RewardPool {
	pool := k.GetRewardPool(ctx)
	if pool.Initialized {
		return pool
	}

	outstanding := math.ZeroInt()
	for _, node := range k.GetAllLightNodes(ctx) {
		if credited, ok := math.NewIntFromString(node.AccumulatedRewards); ok && credited.IsPositive() {
			outstanding = outstanding.Add(credited)
		}
	}

	reserved := k.ModuleBalance(ctx).Sub(outstanding)
	if reserved.IsNegative() {
		// The module already owes more than it holds. Reserve nothing and let
		// incoming fees close the gap rather than compounding it.
		reserved = math.ZeroInt()
	}

	pool = types.RewardPool{
		Reserved:               reserved,
		Payable:                math.ZeroInt(),
		Outstanding:            outstanding,
		Initialized:            true,
		LastDistributionHeight: ctx.BlockHeight(),
	}
	if err := k.SetRewardPool(ctx, pool); err != nil {
		k.logger.Error("failed to initialize lightnode reward pool", "error", err)
		return pool
	}

	k.logger.Info("lightnode reward pool initialized",
		"reserved", reserved.String(),
		"outstanding", outstanding.String(),
		"height", ctx.BlockHeight(),
	)
	return pool
}

// DistributableRewards returns what a distribution run may hand out: the module
// balance less the reserved pool and less rewards already credited but unclaimed.
// With fees arriving every block, this is exactly the accrual since the previous
// run.
func (k Keeper) DistributableRewards(ctx sdk.Context) math.Int {
	pool := k.GetRewardPool(ctx)
	available := k.ModuleBalance(ctx).Sub(pool.Reserved).Sub(pool.Outstanding)
	if available.IsNegative() {
		return math.ZeroInt()
	}
	return available
}

// addOutstanding records rewards credited to operators (positive) or paid out
// and no longer owed (negative).
func (k Keeper) addOutstanding(ctx sdk.Context, delta math.Int) {
	if delta.IsZero() {
		return
	}
	pool := k.GetRewardPool(ctx)
	pool.Outstanding = pool.Outstanding.Add(delta)
	if pool.Outstanding.IsNegative() {
		pool.Outstanding = math.ZeroInt()
	}
	if err := k.SetRewardPool(ctx, pool); err != nil {
		k.logger.Error("failed to update lightnode outstanding rewards", "error", err)
	}
}

// settleDistribution closes a distribution run in one write.
//
// `credited` is what operators earned this run; `available` is everything that
// was distributable before it. Whatever was available and NOT earned is swept
// into Reserved, which is the load-bearing half of the rule: left in the balance
// it would simply be distributable again next run, rebuilding the pot into a
// prize for whoever is registered when participation finally rises. Reserved, it
// stays directable by the same explicit governance decision as the rest -
// nobody earned it.
//
// Payable (reserve governance has released back into distribution) is spent
// first and is exempt from the sweep, so a release drains to operators over time
// rather than bouncing straight back into Reserved.
func (k Keeper) settleDistribution(ctx sdk.Context, credited, available math.Int) {
	pool := k.GetRewardPool(ctx)

	spentFromPayable := credited
	if spentFromPayable.GT(pool.Payable) {
		spentFromPayable = pool.Payable
	}
	pool.Payable = pool.Payable.Sub(spentFromPayable)
	pool.Outstanding = pool.Outstanding.Add(credited)

	if swept := available.Sub(credited).Sub(pool.Payable); swept.IsPositive() {
		pool.Reserved = pool.Reserved.Add(swept)
	}
	pool.LastDistributionHeight = ctx.BlockHeight()
	if MonthlyCapEnabled != nil && MonthlyCapEnabled(ctx) {
		pool.LastDistributionTime = ctx.BlockTime().Unix()
	}

	if err := k.SetRewardPool(ctx, pool); err != nil {
		k.logger.Error("failed to settle lightnode distribution", "error", err)
	}
}

// MonthlyCapEnabled answers, per block and from chain state, whether the
// per-node bound is the monthly one prorated over block time. Wired by the
// application to the lightnode-monthly-cap protocol feature; unset means off.
var MonthlyCapEnabled func(ctx sdk.Context) bool

// nodeBound is the most one node may be credited in this settlement. From the
// lightnode-monthly-cap switch it is max_reward_per_month_per_node prorated
// over the block time elapsed since the previous settlement, scaled by uptime,
// so a month pays the decided 2,000 QOR at any block cadence. The first
// settlement after the switch has no previous timestamp and falls back to the
// per-block bound once; it stamps the time for the next one.
//
// From lightnode-registration-window the elapsed span starts at the later of
// the previous settlement and the node's own registration, so a node is never
// paid for time before it existed.
//
// From lightnode-monthly-elapsed-clamp the elapsed span counts at most one
// reward month (30 days).
func (k Keeper) nodeBound(ctx sdk.Context, params types.Params, pool types.RewardPool, node types.LightNodeInfo, elapsedBlocks int64, uptime math.LegacyDec) math.Int {
	window := RegistrationWindowEnabled != nil && RegistrationWindowEnabled(ctx)
	if window && node.RegisteredAt > pool.LastDistributionHeight {
		elapsedBlocks = ctx.BlockHeight() - node.RegisteredAt
	}
	if MonthlyCapEnabled == nil || !MonthlyCapEnabled(ctx) || pool.LastDistributionTime <= 0 {
		return entitlement(params.MaxRewardPerBlock(), elapsedBlocks, uptime)
	}
	since := pool.LastDistributionTime
	if window && node.RegisteredAtTime > since {
		since = node.RegisteredAtTime
	}
	seconds := ctx.BlockTime().Unix() - since
	if seconds > types.SecondsPerRewardMonth && MonthlyElapsedClampEnabled != nil && MonthlyElapsedClampEnabled(ctx) {
		// The bound is a rate per month, not an allowance that piles up: a
		// settlement after a gap longer than a month credits a month's
		// maximum at most.
		seconds = types.SecondsPerRewardMonth
	}
	return monthlyEntitlement(params.MaxRewardPerMonth(), seconds, uptime)
}

// RegistrationWindowEnabled answers, per block and from chain state, whether a
// node's reward bound starts no earlier than its registration. Wired by the
// application to the lightnode-registration-window protocol feature; unset
// means off.
var RegistrationWindowEnabled func(ctx sdk.Context) bool

// MonthlyElapsedClampEnabled answers, per block and from chain state, whether
// the seconds the monthly bound is prorated over are clamped to one reward
// month. Wired by the application to the lightnode-monthly-elapsed-clamp
// protocol feature; unset means off.
var MonthlyElapsedClampEnabled func(ctx sdk.Context) bool

// monthlyEntitlement is perMonth x seconds / 30 days x uptime.
func monthlyEntitlement(perMonth math.Int, seconds int64, uptime math.LegacyDec) math.Int {
	if seconds <= 0 || perMonth.IsNil() || !perMonth.IsPositive() || !uptime.IsPositive() {
		return math.ZeroInt()
	}
	return math.LegacyNewDecFromInt(perMonth).MulInt64(seconds).QuoInt64(types.SecondsPerRewardMonth).Mul(uptime).TruncateInt()
}

// entitlement is the most a node may be credited for `blocks` elapsed: the
// per-block bound, scaled by the node's uptime. Uptime scales the bound rather
// than merely gating it at min_uptime_for_rewards, so there is something to earn
// by running better than the threshold.
func entitlement(perBlock math.Int, blocks int64, uptime math.LegacyDec) math.Int {
	if blocks <= 0 || perBlock.IsNil() || !perBlock.IsPositive() || !uptime.IsPositive() {
		return math.ZeroInt()
	}
	return math.LegacyNewDecFromInt(perBlock).MulInt64(blocks).Mul(uptime).TruncateInt()
}

// ReleaseReserve moves uqor out of the reserved pool. With an empty destination
// the coins stay in the module account and simply become distributable to light
// nodes through the normal proportional split; with a destination they are sent
// there. Governance-gated at the message layer: nobody earned the reserved pool,
// so where it goes has to be a decision rather than a race.
func (k Keeper) ReleaseReserve(ctx sdk.Context, amount math.Int, destination string) error {
	if amount.IsNil() || !amount.IsPositive() {
		return types.ErrInvalidParams.Wrap("release amount must be positive")
	}

	pool := k.GetRewardPool(ctx)
	if !pool.Initialized {
		return types.ErrInvalidParams.Wrap(
			"reward pool accounting is not established yet; it is set up by the coordinated upgrade handler")
	}
	if amount.GT(pool.Reserved) {
		return types.ErrInvalidParams.Wrapf(
			"cannot release %s uqor, reserved pool holds %s uqor", amount, pool.Reserved)
	}

	if destination != "" {
		addr, err := sdk.AccAddressFromBech32(destination)
		if err != nil {
			return types.ErrInvalidParams.Wrapf("invalid destination: %s", err)
		}
		if k.bankKeeper == nil {
			return types.ErrInvalidParams.Wrap("bank keeper unavailable")
		}
		coins := sdk.NewCoins(sdk.NewCoin("uqor", amount))
		if err := k.bankKeeper.SendCoinsFromModuleToAccount(ctx, types.ModuleName, addr, coins); err != nil {
			return err
		}
	}

	pool.Reserved = pool.Reserved.Sub(amount)
	if destination == "" {
		// Released into distribution: earmarked as payable so the ordinary
		// settlement sweep does not simply reserve it again next run.
		pool.Payable = pool.Payable.Add(amount)
	}
	if err := k.SetRewardPool(ctx, pool); err != nil {
		return err
	}

	ctx.EventManager().EmitEvent(
		sdk.NewEvent(
			types.EventTypeLightNodeReserveRelease,
			sdk.NewAttribute(types.AttributeKeyRewardAmount, amount.String()),
			sdk.NewAttribute(types.AttributeKeyDestination, destination),
		),
	)

	k.logger.Info("lightnode reserve released",
		"amount", amount.String(),
		"destination", destination,
		"reserved_remaining", pool.Reserved.String(),
	)
	return nil
}
