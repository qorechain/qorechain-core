package keeper

import (
	"context"

	"cosmossdk.io/math"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"github.com/qorechain/qorechain-core/x/stakingtier/types"
)

type queryServer struct{ k Keeper }

// NewQueryServer returns the stakingtier Query service.
func NewQueryServer(k Keeper) types.QueryServer { return queryServer{k: k} }

var _ types.QueryServer = queryServer{}

func (q queryServer) Params(goCtx context.Context, _ *types.QueryParamsRequest) (*types.QueryParamsResponse, error) {
	p := q.k.GetParams(sdk.UnwrapSDKContext(goCtx))
	tiers := make([]*types.LockTierView, 0, len(p.LockTiers))
	for _, t := range p.LockTiers {
		tiers = append(tiers, &types.LockTierView{Months: t.Months, BonusBps: t.BonusBps})
	}
	return &types.QueryParamsResponse{
		LockTiers:             tiers,
		LightNodeBonusBps:     p.LightNodeBonusBps,
		ValidatorBonusBps:     p.ValidatorBonusBps,
		MaxTotalApyBps:        p.MaxTotalAPYBps,
		EarlyUnlockPenaltyBps: p.EarlyUnlockPenaltyBps,
		Enabled:               p.Enabled,
		MinLockAmount:         p.MinLock().String(),
	}, nil
}

// Locks lists a holder's locks with what they cover today and their projected
// bonus at the last settlement's base yield.
func (q queryServer) Locks(goCtx context.Context, req *types.QueryLocksRequest) (*types.QueryLocksResponse, error) {
	if req == nil {
		return nil, status.Error(codes.InvalidArgument, "empty request")
	}
	holder, err := sdk.AccAddressFromBech32(req.Holder)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "holder: %v", err)
	}
	ctx := sdk.UnwrapSDKContext(goCtx)
	k := q.k
	params := k.GetParams(ctx)
	pool := k.GetPool(ctx)
	now := ctx.BlockTime().Unix()
	base := pool.LastBaseAPYBps
	s := &settleState{k: k, ctx: ctx, params: params,
		validators: map[string]*stakingtypes.Validator{}, lightNode: map[string]bool{}}
	ln := s.runsActiveLightNode(req.Holder)

	locks := k.LocksOf(ctx, holder)
	byVal := map[string][]int{}
	for i, l := range locks {
		byVal[l.Validator] = append(byVal[l.Validator], i)
	}
	eff := make([]math.LegacyDec, len(locks))
	for valStr, idx := range byVal {
		for _, i := range idx {
			eff[i] = math.LegacyZeroDec()
		}
		valAddr, err := sdk.ValAddressFromBech32(valStr)
		if err != nil {
			continue
		}
		del, err := k.staking.GetDelegation(ctx, holder, valAddr)
		if err != nil {
			continue
		}
		group := make([]types.Lock, len(idx))
		for j, i := range idx {
			group[j] = locks[i]
		}
		for j, e := range effectiveShares(group, del.Shares) {
			eff[idx[j]] = e
		}
	}

	total := k.GetClaimable(ctx, holder)
	claimable := total
	views := make([]*types.LockView, 0, len(locks))
	for i, l := range locks {
		total = total.Add(l.Accrued)
		view := &types.LockView{
			Id: l.ID, Validator: l.Validator, LockedShares: eff[i].String(), Months: l.Months,
			TierBonusBps: l.TierBonusBps, StartHeight: l.StartHeight, StartTime: l.StartTime, EndTime: l.EndTime,
			AccruedBonus: l.Accrued.String(), Released: l.Released || l.EndTime <= now,
			LockedAmount: "0", ProjectedBonusBps: "0", ProjectedBonusToExpiry: "0",
		}
		v := s.validator(l.Validator)
		if v != nil {
			tokens := v.TokensFromShares(eff[i]).TruncateInt()
			view.LockedAmount = tokens.String()
			selfBond := holder.Equals(sdk.AccAddress(mustVal(l.Validator)))
			validatorPart := math.LegacyZeroDec()
			hasPart := selfBond && validatorActive(v)
			if hasPart {
				validatorPart = validatorBonusRate(params, base)
				view.ValidatorBonusBps = params.ValidatorBonusBps
			}
			lockBase := lockBaseRate(base, v, selfBond, validatorPart, hasPart)
			if ln {
				view.LightNodeBonusBps = params.LightNodeBonusBps
			}
			rate := lockBonusRate(params, l.TierBonusBps, ln, lockBase)
			view.ProjectedBonusBps = rate.Add(validatorPart).String()
			from := pool.LastSettleTime
			if l.StartTime > from {
				from = l.StartTime
			}
			if !view.Released && params.Enabled && l.EndTime > from {
				view.ProjectedBonusToExpiry = types.BonusOwed(tokens, rate, l.EndTime-from).String()
			}
		}
		views = append(views, view)
	}
	return &types.QueryLocksResponse{Locks: views, Claimable: claimable.String(), TotalClaimable: total.String()}, nil
}

func mustVal(s string) sdk.ValAddress {
	v, _ := sdk.ValAddressFromBech32(s)
	return v
}

func (q queryServer) Pool(goCtx context.Context, _ *types.QueryPoolRequest) (*types.QueryPoolResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	p := q.k.GetPool(ctx)
	return &types.QueryPoolResponse{
		Balance:            q.k.ModuleBalance(ctx).String(),
		Outstanding:        p.Outstanding.String(),
		Surplus:            q.k.Surplus(ctx, p).String(),
		TotalMinted:        p.TotalMinted.String(),
		TotalPaid:          p.TotalPaid.String(),
		TotalForfeited:     p.TotalForfeited.String(),
		TotalPenaltyBurned: p.TotalPenaltyBurned.String(),
		LastSettleTime:     p.LastSettleTime,
		LastSettleHeight:   p.LastSettleHeight,
		LastOwed:           p.LastOwed.String(),
		LastFunded:         p.LastFunded.String(),
		LastMinted:         p.LastMinted.String(),
		LastBaseApyBps:     p.LastBaseAPYBps.String(),
		LockCount:          p.LockCount,
	}, nil
}
