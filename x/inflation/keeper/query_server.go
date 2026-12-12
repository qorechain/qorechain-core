package keeper

import (
	"context"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/inflation/types"
)

// queryServer serves the read-only inflation queries. The
// module had no query service, so nobody could check the emission cap against
// what had been minted without reading node logs.
type queryServer struct{ k Keeper }

// NewQueryServerImpl returns the inflation module's Query service.
func NewQueryServerImpl(k Keeper) types.QueryServer { return queryServer{k: k} }

var _ types.QueryServer = queryServer{}

// Params returns the stored parameters.
func (q queryServer) Params(goCtx context.Context, _ *types.QueryParamsRequest) (*types.QueryParamsResponse, error) {
	p := q.k.GetParams(sdk.UnwrapSDKContext(goCtx))
	schedule := make([]*types.TierView, 0, len(p.Schedule))
	for _, t := range p.Schedule {
		rate := ""
		if !t.InflationRate.IsNil() {
			rate = t.InflationRate.String()
		}
		schedule = append(schedule, &types.TierView{Year: t.Year, InflationRate: rate})
	}
	return &types.QueryParamsResponse{
		Schedule:           schedule,
		EpochLength:        p.EpochLength,
		Enabled:            p.Enabled,
		EmissionMode:       p.Mode(),
		FixedEpochEmission: p.FixedEmission().String(),
		MaxTotalEmission:   p.EmissionCap().String(),
		TargetApyBps:       p.TargetAPYBps,
	}, nil
}

// EpochInfo returns the epoch state together with the cap and what remains
// under it.
func (q queryServer) EpochInfo(goCtx context.Context, _ *types.QueryEpochInfoRequest) (*types.QueryEpochInfoResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	p := q.k.GetParams(ctx)
	info := q.k.GetEpochInfo(ctx)
	minted := info.TotalMinted
	if minted.IsNil() {
		minted = math.ZeroInt()
	}
	capAmt := p.EmissionCap()
	remaining := ""
	if capAmt.IsPositive() {
		r := capAmt.Sub(minted)
		if r.IsNegative() {
			r = math.ZeroInt()
		}
		remaining = r.String()
	}
	return &types.QueryEpochInfoResponse{
		CurrentEpoch:         info.CurrentEpoch,
		CurrentYear:          info.CurrentYear,
		BlockStart:           info.BlockStart,
		NextEpochHeight:      info.BlockStart + p.EpochLength,
		TotalMinted:          minted.String(),
		MaxTotalEmission:     capAmt.String(),
		RemainingEmission:    remaining,
		CurrentInflationRate: q.k.GetCurrentInflationRate(ctx).String(),
	}, nil
}

// Rate returns the current annual rate and what the next epoch would mint at
// the current supply, computed as MintEpochEmission computes it (effective
// mode, epoch scaling switch, clamped to the cap); in target_apy mode for an
// epoch of its nominal length. The staking tier bonus settled at the epoch
// boundary is not included. Read-only.
func (q queryServer) Rate(goCtx context.Context, _ *types.QueryRateRequest) (*types.QueryRateResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	p := q.k.GetParams(ctx)
	info := q.k.GetEpochInfo(ctx)
	minted := info.TotalMinted
	if minted.IsNil() {
		minted = math.ZeroInt()
		info.TotalMinted = minted
	}
	rate := q.k.GetCurrentInflationRate(ctx)
	mode := p.Mode()
	var emission math.Int
	switch {
	case !p.Enabled:
		emission = math.ZeroInt()
	case TargetAPYEnabled != nil && TargetAPYEnabled(ctx) && mode == types.EmissionModeTargetAPY:
		// For a full nominal epoch, not the time elapsed so far in this one: the minting path sizes the epoch when it ends.
		emission = q.k.targetAPYEmissionFor(ctx, p, info, p.NominalEpochSeconds())
	default:
		supply := q.k.bankKeeper.GetSupply(ctx, "uqor").Amount
		scaled := EpochScalingEnabled != nil && EpochScalingEnabled(ctx)
		emission = p.EpochEmissionScaled(rate, supply, minted, scaled)
	}
	return &types.QueryRateResponse{
		CurrentRate:   rate.String(),
		EpochEmission: emission.String(),
		EmissionMode:  mode,
		CurrentEpoch:  info.CurrentEpoch,
		CurrentYear:   info.CurrentYear,
		EpochLength:   p.EpochLength,
		EpochsPerYear: p.EpochsPerYear(),
	}, nil
}
