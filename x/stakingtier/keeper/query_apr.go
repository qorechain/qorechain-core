package keeper

import (
	"context"
	"fmt"
	"strings"

	"cosmossdk.io/math"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"github.com/qorechain/qorechain-core/x/stakingtier/types"
)

// THE APR QUERIES. Wallets and the dashboard used to rebuild the effective
// yield off-chain from the pool's last_base_apy_bps. These queries state it
// with the settlement's own rules (rates.go), so what they report is what the
// next settlement credits at the last measured base:
//
//   - base: the pool's last_base_apy_bps (gross), net of the validator's
//     commission for a delegator, gross on an operator's own self-bond;
//   - validator bonus: on an active validator's whole self-bond, cut to the
//     room above the gross base;
//   - lock bonus: the term's bonus fixed at lock time plus the light node
//     bonus, cut to the room above the lock's base (plus the validator bonus
//     on an operator's own lock);
//   - nothing when the protocol feature or the enabled param is off.
//
// The bonus is funded from the module surplus and the emission cap; when the
// funding falls short it is paid pro rata, so every rate is also given scaled
// by the latest settlement's funding ratio. Read-only: no state, no switch.

// aprContext is what both APR queries read once.
type aprContext struct {
	params  types.Params
	enabled bool
	gross   math.LegacyDec
	ratio   math.LegacyDec
	base    *types.AprBase
}

func (k Keeper) aprContext(ctx sdk.Context) aprContext {
	params := k.GetParams(ctx)
	pool := k.GetPool(ctx)
	enabled := featureOn(ctx) && params.Enabled
	gross := pool.LastBaseAPYBps
	ratio := math.LegacyOneDec()
	if pool.LastOwed.IsPositive() {
		ratio = math.LegacyNewDecFromInt(pool.LastFunded).QuoInt(pool.LastOwed)
		if ratio.GT(math.LegacyOneDec()) {
			ratio = math.LegacyOneDec()
		}
	}
	source := "emission"
	switch {
	case pool.LastSettleTime <= 0:
		source = "not_settled"
	case !gross.IsPositive():
		source = "fees_only"
	}
	return aprContext{
		params: params, enabled: enabled, gross: gross, ratio: ratio,
		base: &types.AprBase{
			GrossBaseAprBps:   gross.String(),
			ComputedHeight:    pool.LastSettleHeight,
			ComputedTime:      pool.LastSettleTime,
			Source:            source,
			LastOwed:          pool.LastOwed.String(),
			LastFunded:        pool.LastFunded.String(),
			BonusFundingRatio: ratio.String(),
			BonusEnabled:      enabled,
			MaxTotalApyBps:    params.MaxTotalAPYBps,
		},
	}
}

func (q queryServer) Apr(goCtx context.Context, req *types.QueryAprRequest) (*types.QueryAprResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "empty request")
	}
	ctx := sdk.UnwrapSDKContext(goCtx)
	a := q.k.aprContext(ctx)
	base := a.gross
	res := &types.QueryAprResponse{
		Base:                       a.base,
		LightNodeBonusBps:          a.params.LightNodeBonusBps,
		ValidatorBonusBps:          a.params.ValidatorBonusBps,
		ValidatorEffectiveBonusBps: "0",
	}
	if req.Validator != "" {
		valAddr, err := sdk.ValAddressFromBech32(req.Validator)
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "validator: %v", err)
		}
		v, err := q.k.staking.GetValidator(ctx, valAddr)
		if err != nil {
			return nil, status.Errorf(codes.NotFound, "validator %s not found", req.Validator)
		}
		res.Validator, res.Commission = req.Validator, v.Commission.Rate.String()
		base = types.NetOfCommission(a.gross, v.Commission.Rate)
	}
	res.BaseAprBps = base.String()
	for _, t := range a.params.LockTiers {
		eff := math.LegacyZeroDec()
		if a.enabled {
			eff = lockBonusRate(a.params, t.BonusBps, false, base)
		}
		res.Tiers = append(res.Tiers, &types.TierAprView{
			Months: t.Months, BonusBps: t.BonusBps,
			EffectiveBonusBps: eff.String(), EffectiveAprBps: base.Add(eff).String(),
		})
	}
	if a.enabled {
		res.ValidatorEffectiveBonusBps = validatorBonusRate(a.params, a.gross).String()
	}
	return res, nil
}

// weighted accumulates amount-weighted rates.
type weighted struct {
	amount       math.Int
	rate, funded math.LegacyDec
}

func newWeighted() weighted {
	return weighted{amount: math.ZeroInt(), rate: math.LegacyZeroDec(), funded: math.LegacyZeroDec()}
}

func (w *weighted) add(amount math.Int, rate, funded math.LegacyDec) {
	w.amount = w.amount.Add(amount)
	w.rate = w.rate.Add(rate.MulInt(amount))
	w.funded = w.funded.Add(funded.MulInt(amount))
}

func (w weighted) rates() (string, string) {
	if !w.amount.IsPositive() {
		return "0.000000000000000000", "0.000000000000000000"
	}
	return w.rate.QuoInt(w.amount).String(), w.funded.QuoInt(w.amount).String()
}

func (q queryServer) DelegatorApr(goCtx context.Context, req *types.QueryDelegatorAprRequest) (*types.QueryDelegatorAprResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "empty request")
	}
	delAddr, err := sdk.AccAddressFromBech32(req.Delegator)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "delegator: %v", err)
	}
	ctx := sdk.UnwrapSDKContext(goCtx)
	k := q.k
	a := k.aprContext(ctx)

	var dels []stakingtypes.Delegation
	if req.Validator != "" {
		valAddr, err := sdk.ValAddressFromBech32(req.Validator)
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "validator: %v", err)
		}
		if d, err := k.staking.GetDelegation(ctx, delAddr, valAddr); err == nil {
			dels = append(dels, d)
		}
	} else {
		dels, err = k.staking.GetDelegatorDelegations(ctx, delAddr, ^uint16(0))
		if err != nil {
			return nil, status.Errorf(codes.Internal, "delegations: %v", err)
		}
	}

	s := &settleState{k: k, ctx: ctx, params: a.params,
		validators: map[string]*stakingtypes.Validator{}, lightNode: map[string]bool{}}
	ln, lnReason := s.lightNodeStatus(req.Delegator)
	if !a.enabled {
		lnReason = "staking tier bonus disabled; " + lnReason
	}

	locksByVal := map[string][]types.Lock{}
	for _, l := range k.LocksOf(ctx, delAddr) {
		locksByVal[l.Validator] = append(locksByVal[l.Validator], l)
	}

	now := ctx.BlockTime().Unix()
	res := &types.QueryDelegatorAprResponse{
		Delegator: req.Delegator, Base: a.base, LightNodeBonus: ln, LightNodeReason: lnReason,
	}
	all := newWeighted()
	for _, d := range dels {
		v := s.validator(d.ValidatorAddress)
		if v == nil {
			continue
		}
		valAddr, err := sdk.ValAddressFromBech32(d.ValidatorAddress)
		if err != nil {
			continue
		}
		da := k.delegationApr(a, v, delAddr.Equals(sdk.AccAddress(valAddr)), d.Shares,
			locksByVal[d.ValidatorAddress], ln, now)
		da.Validator = d.ValidatorAddress
		for _, p := range da.Positions {
			amt, _ := math.NewIntFromString(p.Amount)
			r, _ := math.LegacyNewDecFromStr(p.EffectiveAprBps)
			f, _ := math.LegacyNewDecFromStr(p.EffectiveAprAtLastFundingBps)
			all.add(amt, r, f)
		}
		res.Delegations = append(res.Delegations, da)
	}
	res.TotalDelegated = all.amount.String()
	res.EffectiveAprBps, res.EffectiveAprAtLastFundingBps = all.rates()
	return res, nil
}

// delegationApr splits one delegation into its open locks and the unlocked
// rest and rates each the way SettleEpochBonus.owed does.
func (k Keeper) delegationApr(a aprContext, v *stakingtypes.Validator, selfBond bool, shares math.LegacyDec,
	locks []types.Lock, lightNode bool, now int64,
) *types.DelegationApr {
	p := a.params
	active := validatorActive(v)
	tokens := v.TokensFromShares(shares).TruncateInt()

	// The validator bonus on the operator's own self-bond (settlement step 3).
	hasPart := a.enabled && selfBond && active && p.ValidatorBonusBps > 0
	validatorPart := math.LegacyZeroDec()
	if hasPart {
		validatorPart = validatorBonusRate(p, a.gross)
	}
	posBase := types.NetOfCommission(a.gross, v.Commission.Rate)
	if selfBond {
		posBase = a.gross
	}
	funded := func(bonus math.LegacyDec) math.LegacyDec { return posBase.Add(bonus.Mul(a.ratio)) }
	validatorReason := func() string {
		switch {
		case !selfBond:
			return ""
		case hasPart:
			return fmt.Sprintf("validator self-bond +%d bps", p.ValidatorBonusBps)
		case !active:
			return "validator not bonded or jailed: no validator bonus"
		}
		return ""
	}

	out := &types.DelegationApr{
		Commission: v.Commission.Rate.String(), ValidatorActive: active, SelfBond: selfBond,
		DelegatedAmount: tokens.String(),
	}
	w := newWeighted()
	locked := math.ZeroInt()
	eff := effectiveShares(locks, shares)
	for i, l := range locks {
		if !isOpen(l, now) || !eff[i].IsPositive() {
			continue
		}
		amt := v.TokensFromShares(eff[i]).TruncateInt()
		locked = locked.Add(amt)
		lockBonus := math.LegacyZeroDec()
		lnBps := uint32(0)
		if a.enabled {
			lockBase := lockBaseRate(a.gross, v, selfBond, validatorPart, hasPart)
			lockBonus = lockBonusRate(p, l.TierBonusBps, lightNode, lockBase)
			if lightNode {
				lnBps = p.LightNodeBonusBps
			}
		}
		bonus := lockBonus.Add(validatorPart)
		capped := a.enabled && (lockBonus.LT(math.LegacyNewDec(int64(types.LockBonusBps(p, l.TierBonusBps, lightNode, false)))) ||
			(hasPart && validatorPart.LT(math.LegacyNewDec(int64(p.ValidatorBonusBps)))))
		reasons := []string{fmt.Sprintf("%d month lock +%d bps", l.Months, l.TierBonusBps)}
		if lnBps > 0 {
			reasons = append(reasons, fmt.Sprintf("light node +%d bps", lnBps))
		}
		if r := validatorReason(); r != "" {
			reasons = append(reasons, r)
		}
		if capped {
			reasons = append(reasons, fmt.Sprintf("cut to the %d bps ceiling", p.MaxTotalAPYBps))
		}
		if !a.enabled {
			reasons = []string{"staking tier bonus disabled"}
		}
		pos := &types.AprPosition{
			Kind: "lock", LockId: l.ID, Months: l.Months, EndTime: l.EndTime, Amount: amt.String(),
			BaseAprBps: posBase.String(), TierBonusBps: l.TierBonusBps, LightNodeBonusBps: lnBps,
			LockBonusBps: lockBonus.String(), ValidatorBonusBps: validatorPart.String(), BonusBps: bonus.String(),
			EffectiveAprBps: posBase.Add(bonus).String(), EffectiveAprAtLastFundingBps: funded(bonus).String(),
			Capped: capped, Reason: strings.Join(reasons, "; "),
		}
		w.add(amt, posBase.Add(bonus), funded(bonus))
		out.Positions = append(out.Positions, pos)
	}
	out.LockedAmount = locked.String()

	if rest := tokens.Sub(locked); rest.IsPositive() {
		capped := hasPart && validatorPart.LT(math.LegacyNewDec(int64(p.ValidatorBonusBps)))
		reasons := []string{"unlocked: no lock bonus"}
		if r := validatorReason(); r != "" {
			reasons = append(reasons, r)
		}
		if capped {
			reasons = append(reasons, fmt.Sprintf("cut to the %d bps ceiling", p.MaxTotalAPYBps))
		}
		if !a.enabled {
			reasons = []string{"staking tier bonus disabled"}
		}
		out.Positions = append(out.Positions, &types.AprPosition{
			Kind: "unlocked", Amount: rest.String(), BaseAprBps: posBase.String(),
			LockBonusBps: "0.000000000000000000", ValidatorBonusBps: validatorPart.String(), BonusBps: validatorPart.String(),
			EffectiveAprBps: posBase.Add(validatorPart).String(), EffectiveAprAtLastFundingBps: funded(validatorPart).String(),
			Capped: capped, Reason: strings.Join(reasons, "; "),
		})
		w.add(rest, posBase.Add(validatorPart), funded(validatorPart))
	}
	out.EffectiveAprBps, out.EffectiveAprAtLastFundingBps = w.rates()
	return out
}
