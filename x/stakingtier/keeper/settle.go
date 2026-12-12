package keeper

import (
	"strconv"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	licensetypes "github.com/qorechain/qorechain-core/x/license/types"
	lightnodetypes "github.com/qorechain/qorechain-core/x/lightnode/types"
	"github.com/qorechain/qorechain-core/x/stakingtier/types"
)

// HOW THE BONUS IS PAID: ACCRUE, THEN CLAIM.
//
// Each epoch settlement credits every bonus to its lock (or, for the
// validator self-bond bonus and expired locks, to the holder's claimable
// balance), and MsgClaimBonus pays it out. This follows x/lightnode, and it
// keeps the settlement, which runs in x/inflation's begin blocker for every
// lock at once, to plain store writes: a bank transfer with its events per
// holder per epoch would cost far more and grow with every holder, in a block
// step no fee pays for. It is also what gives "an early unlock forfeits the
// lock's unpaid bonus" a precise meaning: what the lock accrued and its
// holder has not claimed.

// settleItem is one bonus owed in a settlement.
type settleItem struct {
	lockIdx  int    // index into locks, or -1 for a validator self-bond bonus
	operator string // claimant of a validator self-bond bonus
	owed     math.Int
}

// settleState caches what one settlement reads, so every lock of a holder or
// a validator sees the same answer and the store is read once.
type settleState struct {
	k          Keeper
	ctx        sdk.Context
	params     types.Params
	validators map[string]*stakingtypes.Validator
	lightNode  map[string]bool
	lnParams   *lightnodetypes.Params
}

func (s *settleState) validator(addr string) *stakingtypes.Validator {
	if v, ok := s.validators[addr]; ok {
		return v
	}
	var out *stakingtypes.Validator
	if va, err := sdk.ValAddressFromBech32(addr); err == nil {
		if v, err := s.k.staking.GetValidator(s.ctx, va); err == nil {
			out = &v
		}
	}
	s.validators[addr] = out
	return out
}

// runsActiveLightNode is the light node bonus condition: an active
// lightnode_operator licence, and a registered light node with status active
// and uptime at least min_uptime_for_rewards.
func (s *settleState) runsActiveLightNode(holder string) bool {
	if v, ok := s.lightNode[holder]; ok {
		return v
	}
	ok, _ := s.lightNodeStatus(holder)
	s.lightNode[holder] = ok
	return ok
}

// lightNodeStatus evaluates the light node bonus condition and says in words
// which part of it holds or fails.
func (s *settleState) lightNodeStatus(holder string) (bool, string) {
	if s.k.license == nil || s.k.lightnode == nil {
		return false, "light node bonus not wired"
	}
	if !s.k.license.HasActiveLicense(s.ctx, holder, licensetypes.FeatureLightNodeOperator) {
		return false, "no active lightnode_operator licence"
	}
	node, found := s.k.lightnode.GetLightNode(s.ctx, holder)
	if !found {
		return false, "no registered light node"
	}
	if node.Status != lightnodetypes.NodeStatusActive {
		return false, "light node status is " + string(node.Status) + ", not active"
	}
	if s.lnParams == nil {
		p := s.k.lightnode.GetParams(s.ctx)
		s.lnParams = &p
	}
	// From lightnode-heartbeat-cursor x/lightnode may mark an overdue node
	// inactive some blocks late (bounded walk), so the overdue rule is applied
	// here directly. The settlement runs in BeginBlock, where
	// the full walk of the previous block's EndBlock would already have marked
	// a node overdue at that height; the rule is therefore evaluated at the
	// previous height, which gives exactly the status the unbounded walk gave.
	if lightNodeOverdueRuleOn(s.ctx) && lightNodeOverdue(node, *s.lnParams, s.ctx.BlockHeight()-1) {
		return false, "light node heartbeat overdue"
	}
	min := s.lnParams.MinUptimeForRewards
	uptime := node.UptimeFactor()
	if !min.IsNil() && uptime.LT(min) {
		return false, "light node uptime " + uptime.String() + " below min_uptime_for_rewards " + min.String()
	}
	return true, "active lightnode_operator licence and active light node, uptime " + uptime.String()
}

// validatorActive is the validator bonus condition: bonded and not jailed.
func validatorActive(v *stakingtypes.Validator) bool {
	return v != nil && v.IsBonded() && !v.IsJailed()
}

// stakerReach is the share of emission that reaches stakers through the fee
// split: x/burn validator_share + staker_share. Both stay in fee_collector,
// and x/distribution takes community_tax from it before it pays validators
// and delegators, so from stakingtier-base-net-of-community-tax the reach is
// (validator_share + staker_share) x (1 - community_tax): 0.47 x 0.98 =
// 0.4606 today. Before it the community tax was left out.
func (k Keeper) stakerReach(ctx sdk.Context) math.LegacyDec {
	if k.burn == nil {
		return math.LegacyZeroDec()
	}
	p := k.burn.GetParams(ctx)
	if p.ValidatorShare.IsNil() || p.StakerShare.IsNil() {
		return math.LegacyZeroDec()
	}
	reach := p.ValidatorShare.Add(p.StakerShare)
	if BaseNetOfCommunityTaxEnabled != nil && BaseNetOfCommunityTaxEnabled(ctx) && CommunityTax != nil {
		tax := CommunityTax(ctx)
		switch {
		case tax.IsNil() || !tax.IsPositive():
		case tax.GTE(math.LegacyOneDec()):
			return math.LegacyZeroDec()
		default:
			reach = reach.Mul(math.LegacyOneDec().Sub(tax))
		}
	}
	return reach
}

// SettleEpochBonus settles the bonus owed since the previous settlement. It is
// called by x/inflation at every epoch boundary, after the base emission, in a
// cache context that is discarded if this returns an error.
//
//  1. The period runs from the pool's clock to the block time, at most
//     maxPeriodSeconds. Each lock accrues over the part of the period it was
//     open; each active validator's self-bond over the whole period.
//  2. The base yield of the period is what baseEmission gives the bonded
//     stake through the fee split. A delegator's base is net of their
//     validator's commission; an operator's self-bond base is gross, because
//     the commission on their own stake comes back to them.
//  3. Validator bonus: validator_bonus_bps on the operator's whole self-bond,
//     cut to the room left under max_total_apy_bps above the base.
//  4. Lock bonus: the term's bonus plus the light node bonus, cut to the room
//     left above the base (and, on an operator's own locked self-bond, above
//     base plus validator bonus).
//  5. Funding: the module's surplus first, then a mint through mint, at most
//     mintable when capped. If the funding is short of what is owed, every
//     bonus is scaled by funded/owed.
//
// Returns what was minted.
func (k Keeper) SettleEpochBonus(ctx sdk.Context, baseEmission, mintable math.Int, capped bool, maxPeriodSeconds int64,
	mint func(ctx sdk.Context, amount math.Int) error,
) (math.Int, error) {
	if !featureOn(ctx) {
		return math.ZeroInt(), nil
	}
	// From stakingtier-settle-work-bound an epoch boundary that finds a round
	// still running continues it; the next round starts at a later epoch and
	// settles from where this one ends.
	if settleBoundOn(ctx) {
		if r, ok := k.GetSettleRound(ctx); ok {
			return k.stepSettleRound(ctx, r, MaxSettleWorkPerBlock, mintable, capped, mint)
		}
	}
	now := ctx.BlockTime().Unix()
	pool := k.GetPool(ctx)
	if pool.LastSettleTime <= 0 || now <= pool.LastSettleTime {
		// No clock yet (or no time passed): start it here, owe nothing.
		if pool.LastSettleTime <= 0 {
			pool.LastSettleTime, pool.LastSettleHeight = now, ctx.BlockHeight()
			return math.ZeroInt(), k.setPool(ctx, pool)
		}
		return math.ZeroInt(), nil
	}
	from := pool.LastSettleTime
	if maxPeriodSeconds > 0 && now-from > maxPeriodSeconds {
		from = now - maxPeriodSeconds
	}
	period := now - from
	params := k.GetParams(ctx)
	if settleBoundOn(ctx) && !k.settleWorkFits(ctx, params) {
		return k.startSettleRound(ctx, params, from, now, period, baseEmission, mintable, capped, mint)
	}
	locks := k.AllLocks(ctx)

	items := []settleItem{}
	base := math.LegacyZeroDec()
	if params.Enabled {
		bonded, err := k.staking.TotalBondedTokens(ctx)
		if err != nil {
			bonded = math.ZeroInt()
		}
		base = types.BaseAPYBps(baseEmission, bonded, k.stakerReach(ctx), period)
		items = k.owed(ctx, params, locks, base, from, now, period)
	}

	totalOwed := math.ZeroInt()
	for _, it := range items {
		totalOwed = totalOwed.Add(it.owed)
	}

	// Funding: surplus first, then mint, at most what the cap still allows.
	fromSurplus := k.Surplus(ctx, pool)
	if fromSurplus.GT(totalOwed) {
		fromSurplus = totalOwed
	}
	toMint := totalOwed.Sub(fromSurplus)
	if capped && toMint.GT(mintable) {
		toMint = mintable
	}
	if toMint.IsNegative() {
		toMint = math.ZeroInt()
	}
	if toMint.IsPositive() {
		if err := mint(ctx, toMint); err != nil {
			return math.ZeroInt(), err
		}
	}
	funded := fromSurplus.Add(toMint)

	// Credit, pro rata when short. Rounding dust stays as surplus.
	credited := math.ZeroInt()
	changed := make([]bool, len(locks))
	for _, it := range items {
		c := types.ProRata(it.owed, funded, totalOwed)
		if !c.IsPositive() {
			continue
		}
		credited = credited.Add(c)
		if it.lockIdx >= 0 {
			locks[it.lockIdx].Accrued = locks[it.lockIdx].Accrued.Add(c)
			changed[it.lockIdx] = true
			continue
		}
		if op, err := sdk.AccAddressFromBech32(it.operator); err == nil {
			k.addClaimable(ctx, op, c)
		}
	}
	for i, l := range locks {
		switch {
		case l.Released:
			// Its last period is settled now.
			k.finalize(ctx, l)
		case changed[i]:
			if err := k.setLock(ctx, l); err != nil {
				return math.ZeroInt(), err
			}
		}
	}

	pool.Outstanding = pool.Outstanding.Add(credited)
	pool.TotalMinted = pool.TotalMinted.Add(toMint)
	pool.LastOwed, pool.LastFunded, pool.LastMinted = totalOwed, funded, toMint
	pool.LastBaseAPYBps = base
	pool.LastSettleTime, pool.LastSettleHeight = now, ctx.BlockHeight()
	if err := k.setPool(ctx, pool); err != nil {
		return math.ZeroInt(), err
	}

	ctx.EventManager().EmitEvent(sdk.NewEvent(types.EventTypeBonusSettled,
		sdk.NewAttribute(types.AttributeKeyOwed, totalOwed.String()),
		sdk.NewAttribute(types.AttributeKeyFunded, funded.String()),
		sdk.NewAttribute(types.AttributeKeyMinted, toMint.String()),
		sdk.NewAttribute(types.AttributeKeyBaseAPYBps, base.String()),
		sdk.NewAttribute(types.AttributeKeyPeriodSeconds, strconv.FormatInt(period, 10)),
	))
	return toMint, nil
}

// owed lists every bonus owed for the period [from, now].
func (k Keeper) owed(ctx sdk.Context, params types.Params, locks []types.Lock, base math.LegacyDec,
	from, now, period int64,
) []settleItem {
	s := &settleState{k: k, ctx: ctx, params: params,
		validators: map[string]*stakingtypes.Validator{}, lightNode: map[string]bool{}}
	items, validatorPart := k.validatorItems(ctx, params, base, period)
	return append(items, k.lockItems(ctx, s, params, locks, base, validatorPart, from, now, period)...)
}

// validatorItems lists the validator bonus on every active validator's
// self-bond, and the part of it that bonus takes from the ceiling, for the
// operator's own locks.
func (k Keeper) validatorItems(ctx sdk.Context, params types.Params, base math.LegacyDec, period int64,
) ([]settleItem, map[string]math.LegacyDec) {
	var items []settleItem
	validatorPart := map[string]math.LegacyDec{}
	if params.ValidatorBonusBps > 0 {
		bonded, err := k.staking.GetBondedValidatorsByPower(ctx)
		if err == nil {
			for i := range bonded {
				v := bonded[i]
				if !validatorActive(&v) {
					continue
				}
				valAddr, err := sdk.ValAddressFromBech32(v.OperatorAddress)
				if err != nil {
					continue
				}
				op := sdk.AccAddress(valAddr)
				del, err := k.staking.GetDelegation(ctx, op, valAddr)
				if err != nil {
					continue
				}
				rate := validatorBonusRate(params, base)
				validatorPart[v.OperatorAddress] = rate
				owed := types.BonusOwed(v.TokensFromShares(del.Shares).TruncateInt(), rate, period)
				if owed.IsPositive() {
					items = append(items, settleItem{lockIdx: -1, operator: op.String(), owed: owed})
				}
			}
		}
	}
	return items, validatorPart
}

// lockItems lists the lock bonuses owed for the period [from, now]; lockIdx
// indexes locks. Every lock of a delegation must be in locks for the cap at
// the delegation's shares to be applied as a single settlement applies it.
func (k Keeper) lockItems(ctx sdk.Context, s *settleState, params types.Params, locks []types.Lock, base math.LegacyDec,
	validatorPart map[string]math.LegacyDec, from, now, period int64,
) []settleItem {
	var items []settleItem
	// Locks, grouped per delegation so the cap at the delegation's shares is
	// applied oldest first. locks is in id order, so each group is too. From
	// stakingtier-expired-lock-own-shares only the open locks share the
	// delegation, and an expired lock accrues its last part on its own shares
	// even when the delegation is gone (see settlementShares).
	ownShares := ExpiredLockOwnSharesEnabled != nil && ExpiredLockOwnSharesEnabled(ctx)
	type group struct{ idx []int }
	groups := map[string]*group{}
	var order []string
	for i, l := range locks {
		key := l.Delegator + "/" + l.Validator
		g, ok := groups[key]
		if !ok {
			g = &group{}
			groups[key] = g
			order = append(order, key)
		}
		g.idx = append(g.idx, i)
	}
	for _, key := range order {
		g := groups[key]
		first := locks[g.idx[0]]
		v := s.validator(first.Validator)
		if v == nil {
			continue
		}
		delAddr, err := sdk.AccAddressFromBech32(first.Delegator)
		if err != nil {
			continue
		}
		valAddr, err := sdk.ValAddressFromBech32(first.Validator)
		if err != nil {
			continue
		}
		delShares := math.LegacyZeroDec()
		if del, err := k.staking.GetDelegation(ctx, delAddr, valAddr); err == nil {
			delShares = del.Shares
		} else if !ownShares {
			continue
		}
		group := make([]types.Lock, len(g.idx))
		for j, i := range g.idx {
			group[j] = locks[i]
		}
		var eff []math.LegacyDec
		if ownShares {
			eff = settlementShares(group, delShares, now)
		} else {
			eff = effectiveShares(group, delShares)
		}
		selfBond := delAddr.Equals(sdk.AccAddress(valAddr))
		ln := s.runsActiveLightNode(first.Delegator)
		for j, i := range g.idx {
			l := locks[i]
			start, end := from, now
			if l.StartTime > start {
				start = l.StartTime
			}
			if l.EndTime < end {
				end = l.EndTime
			}
			if end <= start || !eff[j].IsPositive() {
				continue
			}
			tokens := v.TokensFromShares(eff[j]).TruncateInt()
			part, hasPart := validatorPart[l.Validator]
			lockBase := lockBaseRate(base, v, selfBond, part, hasPart)
			rate := lockBonusRate(params, l.TierBonusBps, ln, lockBase)
			owed := types.BonusOwed(tokens, rate, end-start)
			if owed.IsPositive() {
				items = append(items, settleItem{lockIdx: i, owed: owed})
			}
		}
	}
	return items
}

// LightNodeOverdueRuleEnabled answers whether the light node bonus condition
// applies the heartbeat overdue rule itself (feature
// lightnode-heartbeat-cursor). Wired by the application;
// unset means off, as below the v3.2.9 plan height.
var LightNodeOverdueRuleEnabled func(ctx sdk.Context) bool

func lightNodeOverdueRuleOn(ctx sdk.Context) bool {
	return LightNodeOverdueRuleEnabled != nil && LightNodeOverdueRuleEnabled(ctx)
}

// lightNodeOverdue is x/lightnode's grace rule (keeper.markIfOverdue): a node
// whose last heartbeat (or registration) is more than heartbeat_interval +
// heartbeat_grace_period blocks before height is overdue.
func lightNodeOverdue(node lightnodetypes.LightNodeInfo, p lightnodetypes.Params, height int64) bool {
	lastBeat := node.LastHeartbeat
	if lastBeat == 0 {
		lastBeat = node.RegisteredAt
	}
	return height-lastBeat > p.HeartbeatInterval+p.HeartbeatGracePeriod
}
