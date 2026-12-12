package keeper

import (
	"fmt"
	stdmath "math"
	"sort"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/lightnode/types"
)

// RewardStreamingEnabled answers, per block and from chain state, whether a
// settlement streams the pool instead of sweeping everything it did not pay
// into the reserve. Wired by the application to the
// lightnode-reward-streaming protocol feature; unset means off, and off is the
// settlement history was made with.
var RewardStreamingEnabled func(ctx sdk.Context) bool

// EpochInflow returns what the module is expected to receive per inflation
// epoch (light_node_share of one epoch's emission, uqor) and the epoch length
// in blocks, both read from params and state. Wired by the application; unset,
// or a zero answer, means unknown (see distributeStreaming).
var EpochInflow func(ctx sdk.Context) (perEpoch math.Int, epochBlocks int64)

// streamingBufferEpochs is how many epochs of expected inflow a settlement
// keeps in the pool before it sweeps the rest into the reserve.
const streamingBufferEpochs = 2

// streamingInflow is EpochInflow with the unknown case normalised to zero.
func streamingInflow(ctx sdk.Context) (math.Int, int64) {
	if EpochInflow == nil {
		return math.ZeroInt(), 0
	}
	perEpoch, blocks := EpochInflow(ctx)
	if perEpoch.IsNil() || !perEpoch.IsPositive() || blocks <= 0 {
		return math.ZeroInt(), 0
	}
	return perEpoch, blocks
}

// StreamingBuffer is what a settlement keeps in the pool, unpaid and not
// swept: streamingBufferEpochs epochs of expected inflow.
func StreamingBuffer(ctx sdk.Context) math.Int {
	perEpoch, _ := streamingInflow(ctx)
	return perEpoch.MulRaw(streamingBufferEpochs)
}

// eligibleWeight is one node's stake times uptime in a settlement.
type eligibleWeight struct {
	info   types.LightNodeInfo
	weight math.LegacyDec
	uptime math.LegacyDec
}

// eligibleNodes returns the active nodes whose operator holds an active
// light node licence and that meet min_delegated_stake (their real bonded
// stake) and min_uptime_for_rewards, with their weight, and the total weight.
// DistributeRewards' rule plus the licence.
func (k Keeper) eligibleNodes(ctx sdk.Context, params types.Params) ([]eligibleWeight, math.LegacyDec) {
	out := make([]eligibleWeight, 0)
	total := math.LegacyZeroDec()
	for _, node := range k.GetLightNodesByStatus(ctx, string(types.NodeStatusActive)) {
		// The operator licence is checked at registration only; a licence
		// suspended, revoked or expired since stops the node's rewards. Streaming settlements only, so no transaction's gas
		// changes.
		if !k.HasOperatorLicense(ctx, node.Address) {
			continue
		}
		stake := k.GetOperatorStake(ctx, node.Address)
		if stake.LT(params.MinDelegatedStake) {
			continue
		}
		uptime := node.UptimeFactor()
		if uptime.LT(params.MinUptimeForRewards) {
			continue
		}
		w := math.LegacyNewDecFromInt(stake).Mul(uptime)
		out = append(out, eligibleWeight{info: node, weight: w, uptime: uptime})
		total = total.Add(w)
	}
	return out, total
}

// distributeStreaming is the settlement from lightnode-reward-streaming.
//
// The emission reaches the module once per inflation epoch (43,200 blocks on
// mainnet), while settlements run every 100 blocks and bound each node by the
// monthly cap over the time since the previous settlement. Sweeping whatever
// a settlement did not pay therefore reserved almost all of every epoch's
// deposit at the first settlement after it arrived. Here the unpaid part stays
// in the pool and later settlements pay from it:
//
//   - offer = payable (reserve released back into distribution) + the
//     expected inflow per epoch prorated over the blocks since the previous
//     settlement, at most what is distributable. An epoch's deposit is thus
//     offered evenly over the epoch instead of in one go.
//   - each eligible node gets its stake-times-uptime share of the offer,
//     bounded by the monthly cap prorated over the time since the previous
//     settlement and since its registration (nodeBound, unchanged), so a new
//     node is not paid for time before it existed and never grabs the pot.
//     What a capped node cannot take is split again among the others by
//     weight (waterFill), so one large stake does not starve the rest.
//   - what stays unpaid is kept up to a buffer of two epochs of expected
//     inflow; only the excess is swept into the reserve.
//
// With the inflow unknown (EpochInflow unset or zero: emission disabled) the
// offer is everything distributable and the buffer is zero, which is the
// sweep-everything settlement of DistributeRewards.
func (k Keeper) distributeStreaming(ctx sdk.Context, totalBlockRewards math.Int) error {
	available := k.DistributableRewards(ctx)
	if totalBlockRewards.LT(available) {
		available = totalBlockRewards
	}
	if !available.IsPositive() {
		return nil
	}
	pool := k.GetRewardPool(ctx)
	elapsed := ctx.BlockHeight() - pool.LastDistributionHeight
	if elapsed <= 0 {
		return nil
	}

	params := k.GetParams(ctx)
	perEpoch, epochBlocks := streamingInflow(ctx)
	buffer := perEpoch.MulRaw(streamingBufferEpochs)
	offer := available
	if epochBlocks > 0 {
		stream := perEpoch.MulRaw(elapsed).QuoRaw(epochBlocks)
		if o := pool.Payable.Add(stream); o.LT(offer) {
			offer = o
		}
	}

	eligible, totalWeight := k.eligibleNodes(ctx, params)
	if len(eligible) == 0 || totalWeight.IsZero() {
		k.settleStreaming(ctx, math.ZeroInt(), available, buffer)
		return nil
	}

	shares := k.waterFill(ctx, params, pool, eligible, elapsed, offer)
	stats := k.GetStats(ctx)
	distributed := math.ZeroInt()
	for i, nw := range eligible {
		share := shares[i]
		if !share.IsPositive() {
			continue
		}
		accumulated, ok := math.NewIntFromString(nw.info.AccumulatedRewards)
		if !ok {
			accumulated = math.ZeroInt()
		}
		nw.info.AccumulatedRewards = accumulated.Add(share).String()
		if err := k.setLightNode(ctx, nw.info); err != nil {
			k.logger.Warn("failed to update node rewards", "address", nw.info.Address, "error", err)
			continue
		}
		distributed = distributed.Add(share)
	}

	k.settleStreaming(ctx, distributed, available, buffer)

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

// waterFill splits offer among the eligible nodes by weight, each bounded by
// its nodeBound, re-offering what a capped node cannot take to the others by
// weight until no remaining node is capped. Nodes are visited in ascending
// bound/weight (the order in which they reach their bound as the per-weight
// rate rises; ties by address), so one pass after an O(N log N) sort settles
// it. With no node capped every share is weight/total x offer, the plain
// proportional split.
func (k Keeper) waterFill(ctx sdk.Context, params types.Params, pool types.RewardPool, eligible []eligibleWeight, elapsed int64, offer math.Int) []math.Int {
	n := len(eligible)
	shares := make([]math.Int, n)
	bounds := make([]math.Int, n)
	ratios := make([]math.LegacyDec, n)
	order := make([]int, n)
	remainingWeight := math.LegacyZeroDec()
	for i, nw := range eligible {
		shares[i] = math.ZeroInt()
		bounds[i] = k.nodeBound(ctx, params, pool, nw.info, elapsed, nw.uptime)
		order[i] = i
		if nw.weight.IsPositive() {
			ratios[i] = math.LegacyNewDecFromInt(bounds[i]).Quo(nw.weight)
			remainingWeight = remainingWeight.Add(nw.weight)
		}
	}
	sort.SliceStable(order, func(a, b int) bool {
		ia, ib := order[a], order[b]
		wa, wb := eligible[ia].weight.IsPositive(), eligible[ib].weight.IsPositive()
		if wa != wb {
			return wa // zero-weight nodes last; they get nothing
		}
		if wa && !ratios[ia].Equal(ratios[ib]) {
			return ratios[ia].LT(ratios[ib])
		}
		return eligible[ia].info.Address < eligible[ib].info.Address
	})
	remaining := offer
	p := 0
	for ; p < n; p++ {
		i := order[p]
		if !eligible[i].weight.IsPositive() || !remainingWeight.IsPositive() || !remaining.IsPositive() {
			return shares
		}
		share := eligible[i].weight.Quo(remainingWeight).MulInt(remaining).TruncateInt()
		if share.LT(bounds[i]) {
			break
		}
		shares[i] = bounds[i]
		remaining = remaining.Sub(bounds[i])
		remainingWeight = remainingWeight.Sub(eligible[i].weight)
	}
	// Nobody from here on reaches its bound: the rest is split by weight.
	for ; p < n; p++ {
		i := order[p]
		if !eligible[i].weight.IsPositive() || !remainingWeight.IsPositive() || !remaining.IsPositive() {
			continue
		}
		shares[i] = eligible[i].weight.Quo(remainingWeight).MulInt(remaining).TruncateInt()
	}
	return shares
}

// settleStreaming closes a streaming settlement: payable is spent first, the
// credit becomes outstanding, and of what stays distributable only the part
// above the buffer (the payable part excepted) is swept into the reserve.
func (k Keeper) settleStreaming(ctx sdk.Context, credited, available, buffer math.Int) {
	pool := k.GetRewardPool(ctx)

	spentFromPayable := credited
	if spentFromPayable.GT(pool.Payable) {
		spentFromPayable = pool.Payable
	}
	pool.Payable = pool.Payable.Sub(spentFromPayable)
	pool.Outstanding = pool.Outstanding.Add(credited)

	if swept := available.Sub(credited).Sub(pool.Payable).Sub(buffer); swept.IsPositive() {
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

// capLiveAnchor is the first block with the monthly cap
// (lightnode-monthly-cap, the v3.2.3 plan height) on a network, and its block
// time. The retroactive credit starts there for a node registered earlier,
// and it is the fixed point heights are placed in time from when a node's
// registration time is not in state (registered before
// lightnode-registration-window) or its span ends before the plan block.
type capLiveAnchor struct {
	height int64
	time   int64 // unix seconds
}

// capLiveAnchors names both networks explicitly. The height is NOT trusted
// from here: the handler passes the v3.2.3 done height from state, and an
// entry is used only when the two agree (so a fork, a renamed chain or a
// devnet that reuses a chain id never borrows another network's time). A
// chain without a matching entry (a devnet started on v3.2.9, where every
// switch is on from genesis and every node has its registration time) needs
// none; a node there without a registration time is skipped, not guessed.
//
//   - qorechain-vladi (mainnet): v3.2.3 applied at 3,662,051, block time
//     2026-10-20T16:01:21Z (read from the chain).
//   - qorechain-diana (public testnet): v3.2.3 applied at 8,003,746, block time
//     2026-10-15T23:45:52Z (the release log; the public API has pruned that
//     block).
var capLiveAnchors = map[string]capLiveAnchor{
	"qorechain-vladi": {height: 3_662_051, time: 1_792_512_081},
	"qorechain-diana": {height: 8_003_746, time: 1_792_107_952},
}

// anchorFor returns the chain's cap anchor when the v3.2.3 done height read
// from state matches it, nil otherwise.
func anchorFor(ctx sdk.Context, capLiveHeight int64) *capLiveAnchor {
	a, ok := capLiveAnchors[ctx.ChainID()]
	if !ok || capLiveHeight <= 0 || a.height != capLiveHeight {
		return nil
	}
	return &a
}

// timeAt places height h in time on the straight line through a reference
// point (refH, refT) and the current block, as a whole unix second. ok is
// false when the line is undefined.
func timeAt(ctx sdk.Context, h, refH, refT int64) (int64, bool) {
	now, nowT := ctx.BlockHeight(), ctx.BlockTime().Unix()
	if now <= refH || nowT < refT {
		return 0, false
	}
	off := math.NewInt(h).SubRaw(refH).MulRaw(nowT - refT).QuoRaw(now - refH)
	// A point far outside the plan height range can place h
	// beyond int64 seconds: report the line as undefined, never panic in
	// the upgrade handler.
	t := off.AddRaw(refT)
	if !t.IsInt64() {
		return 0, false
	}
	return t.Int64(), true
}

// heartbeatDeadline is the height a node with last heartbeat (or
// registration) last is marked inactive at: last + interval + grace. ok is
// false when an input is negative or the sum overflows int64, so it cannot be
// a real height (governance can set heartbeat params near
// MaxInt64, Validate only bounds them below). A deadline at or past the plan
// block is a real height: the node was active at the plan.
func heartbeatDeadline(last, interval, grace int64) (int64, bool) {
	if last < 0 || interval < 0 || grace < 0 {
		return 0, false
	}
	if interval > stdmath.MaxInt64-last {
		return 0, false
	}
	d := last + interval
	if grace > stdmath.MaxInt64-d {
		return 0, false
	}
	return d + grace, true
}

// retroSpan is the time a node's retroactive credit covers.
//
// Start: the later of the cap going live and the node's registration. A node
// registered before lightnode-registration-window has no registration time;
// its registration height is then placed in time between the anchor and the
// plan block (startEstimated).
//
// End: the plan block, or, for a node that stopped beating, the height it
// would have been marked inactive at (last heartbeat, or registration, plus
// heartbeat_interval plus heartbeat_grace_period, current params), placed in
// time from the anchor and from the node's own registration, whichever is
// earlier (endEstimated). Time it was not beating is therefore not paid, and a node
// that is inactive at the plan block by a few blocks still gets its span.
func retroSpan(ctx sdk.Context, params types.Params, node types.LightNodeInfo, anchor *capLiveAnchor) (start, end int64, startEstimated, endEstimated bool, why string) {
	switch {
	case node.RegisteredAtTime > 0:
		start = node.RegisteredAtTime
		if anchor != nil && anchor.time > start {
			start = anchor.time
		}
	case anchor == nil:
		return 0, 0, false, false, "registration time unknown"
	case node.RegisteredAt <= anchor.height:
		start = anchor.time
	default:
		t, ok := timeAt(ctx, node.RegisteredAt, anchor.height, anchor.time)
		if !ok {
			return 0, 0, false, false, "registration time unknown"
		}
		start, startEstimated = t, true
	}

	end = ctx.BlockTime().Unix()
	last := node.LastHeartbeat
	if last <= 0 {
		last = node.RegisteredAt
	}
	deadline, ok := heartbeatDeadline(last, params.HeartbeatInterval, params.HeartbeatGracePeriod)
	if !ok {
		// The sum overflows or is negative: no real height, so no span can
		// be placed in time. The node is skipped with the reason recorded,
		// never credited from a wrapped value.
		return 0, 0, false, false, "heartbeat deadline out of range"
	}
	if deadline < ctx.BlockHeight() {
		// Placed in time on the line from each known (height, time) point
		// to the plan block: the cap anchor and the node's own
		// registration. Block cadence drifts, so the two lines disagree;
		// the earlier estimate is taken, never later than the
		// plan block.
		t, ok := int64(0), false
		consider := func(c int64, good bool) {
			if good && (!ok || c < t) {
				t, ok = c, true
			}
		}
		if anchor != nil {
			consider(timeAt(ctx, deadline, anchor.height, anchor.time))
		}
		if node.RegisteredAtTime > 0 {
			consider(timeAt(ctx, deadline, node.RegisteredAt, node.RegisteredAtTime))
		}
		if !ok {
			return 0, 0, false, false, "end time unknown"
		}
		// Defence in depth: both lines run through the plan block and the
		// deadline is below it, so t cannot pass the plan block time; the
		// clamp keeps a credit from ever reaching past it if that changes.
		if t > end {
			t = end
		}
		end, endEstimated = t, true
	}
	if end <= start {
		return 0, 0, false, false, "nothing to credit"
	}
	return start, end, startEstimated, endEstimated, ""
}

// streamingMigrated reports whether MigrateRewardStreaming has run.
func (k Keeper) streamingMigrated(ctx sdk.Context) bool {
	return ctx.KVStore(k.storeKey).Has(types.RewardStreamingMigratedKey)
}

// MigrateRewardStreaming is the one-off step of lightnode-reward-streaming,
// run by the release upgrade handler at the plan height. capLiveHeight is the
// v3.2.3 done height read from state by the handler.
//
//  1. The whole reserved pool is released back into light node distribution,
//     as payable (so the settlement does not sweep it again; it drains to
//     operators at the capped rate).
//  2. Each registered node not in `excluded` whose operator holds an active
//     light node licence at the plan block and that meets min_delegated_stake
//     and min_uptime_for_rewards (its lifetime uptime: heartbeats over
//     expected heartbeats, capped at 1) is credited
//     max_reward_per_month_per_node x (retroSpan seconds) / 30 days x uptime
//     into accumulated_rewards, claimable as usual. When the total exceeds
//     what is distributable after the release, every credit is scaled down
//     in proportion.
//  3. The pool's last settlement is moved to this block, so the next
//     settlement does not pay the same seconds again, and the step records
//     that it ran under its own key (the pool record keeps its shape).
//
// Known limits, because state keeps no history of them:
//   - Stake is read at the plan block only. A node that was below
//     min_delegated_stake for part of the span (unpaid then) and bonded
//     before the plan is credited the whole span. Nothing stored tells the
//     two apart: accumulated_rewards is zero both for a node never paid and
//     for one that claimed. Mitigation: the per-node credit table (address,
//     span, uptime, stake, credit) is computed from current state and
//     published before the governance vote; on mainnet at the time of writing one
//     node qualifies, bonded since its registration.
//   - Rewards a node was already credited for the same span (a fraction of
//     a QOR per epoch under the sweep) are not deducted: claimed rewards are
//     not recorded per node.
//
// The step is a no-op once it has run and on a chain whose pool is not
// established.
func (k Keeper) MigrateRewardStreaming(ctx sdk.Context, excluded []string, capLiveHeight int64) (types.RewardStreamingMigration, error) {
	res := types.RewardStreamingMigration{
		Released: math.ZeroInt(), Available: math.ZeroInt(), Credited: math.ZeroInt(),
		Skipped: map[string]string{},
	}
	pool := k.GetRewardPool(ctx)
	if !pool.Initialized || k.streamingMigrated(ctx) {
		return res, nil
	}
	res.Ran = true

	// 1. Release the reserve.
	res.Released = pool.Reserved
	pool.Payable = pool.Payable.Add(pool.Reserved)
	pool.Reserved = math.ZeroInt()
	if err := k.SetRewardPool(ctx, pool); err != nil {
		return res, err
	}
	if res.Released.IsPositive() {
		ctx.EventManager().EmitEvent(sdk.NewEvent(
			types.EventTypeLightNodeReserveRelease,
			sdk.NewAttribute(types.AttributeKeyRewardAmount, res.Released.String()),
			sdk.NewAttribute(types.AttributeKeyDestination, ""),
		))
	}
	res.Available = k.DistributableRewards(ctx)

	// 2. Entitlements.
	skip := map[string]bool{}
	for _, a := range excluded {
		skip[a] = true
	}
	anchor := anchorFor(ctx, capLiveHeight)
	params := k.GetParams(ctx)
	total := math.ZeroInt()
	for _, node := range k.GetAllLightNodes(ctx) {
		if skip[node.Address] {
			res.Skipped[node.Address] = "excluded"
			continue
		}
		if !k.HasOperatorLicense(ctx, node.Address) {
			res.Skipped[node.Address] = "no active operator licence"
			continue
		}
		stake := k.GetOperatorStake(ctx, node.Address)
		if stake.LT(params.MinDelegatedStake) {
			res.Skipped[node.Address] = "below min_delegated_stake"
			continue
		}
		uptime := node.UptimeFactor()
		if uptime.LT(params.MinUptimeForRewards) {
			res.Skipped[node.Address] = "below min_uptime_for_rewards"
			continue
		}
		start, end, startEst, endEst, why := retroSpan(ctx, params, node, anchor)
		if why != "" {
			res.Skipped[node.Address] = why
			continue
		}
		ent := monthlyEntitlement(params.MaxRewardPerMonth(), end-start, uptime)
		if !ent.IsPositive() {
			res.Skipped[node.Address] = "nothing to credit"
			continue
		}
		res.Nodes = append(res.Nodes, types.RetroCreditNode{
			Address: node.Address, StartTime: start, EndTime: end, StartEstimated: startEst, EndEstimated: endEst,
			Uptime: uptime, Stake: stake, Entitlement: ent, Credited: ent,
		})
		total = total.Add(ent)
	}
	if total.GT(res.Available) {
		for i := range res.Nodes {
			res.Nodes[i].Credited = res.Nodes[i].Entitlement.Mul(res.Available).Quo(total)
		}
	}

	// Credit.
	for _, line := range res.Nodes {
		if !line.Credited.IsPositive() {
			continue
		}
		info, found := k.GetLightNode(ctx, line.Address)
		if !found {
			continue
		}
		acc, ok := math.NewIntFromString(info.AccumulatedRewards)
		if !ok {
			acc = math.ZeroInt()
		}
		info.AccumulatedRewards = acc.Add(line.Credited).String()
		if err := k.setLightNode(ctx, info); err != nil {
			return res, err
		}
		res.Credited = res.Credited.Add(line.Credited)
		ctx.EventManager().EmitEvent(sdk.NewEvent(
			types.EventTypeLightNodeRetroCredit,
			sdk.NewAttribute(types.AttributeKeyAddress, line.Address),
			sdk.NewAttribute(types.AttributeKeyRewardAmount, line.Credited.String()),
			sdk.NewAttribute(types.AttributeKeySeconds, fmt.Sprintf("%d", line.EndTime-line.StartTime)),
			sdk.NewAttribute(types.AttributeKeyUptime, line.Uptime.String()),
		))
	}

	// 3. Settle: payable first, the credit is now owed, the last settlement
	// is this block.
	pool = k.GetRewardPool(ctx)
	spent := res.Credited
	if spent.GT(pool.Payable) {
		spent = pool.Payable
	}
	pool.Payable = pool.Payable.Sub(spent)
	pool.Outstanding = pool.Outstanding.Add(res.Credited)
	pool.LastDistributionHeight = ctx.BlockHeight()
	pool.LastDistributionTime = ctx.BlockTime().Unix()
	if err := k.SetRewardPool(ctx, pool); err != nil {
		return res, err
	}
	ctx.KVStore(k.storeKey).Set(types.RewardStreamingMigratedKey, []byte{1})
	if res.Credited.IsPositive() {
		stats := k.GetStats(ctx)
		stats.TotalRewards = stats.TotalRewards.Add(res.Credited)
		stats.LastRewardHeight = ctx.BlockHeight()
		if err := k.SetStats(ctx, stats); err != nil {
			return res, err
		}
	}
	return res, nil
}
