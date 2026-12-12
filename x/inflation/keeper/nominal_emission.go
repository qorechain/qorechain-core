package keeper

import (
	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/inflation/types"
)

// NominalEpochEmission is what one epoch of nominal length mints under the
// current params and state, by the same formula MintEpochEmission uses at the
// boundary (fixed: fixed_epoch_emission; schedule: the tier rate on supply;
// target_apy: the bonded stake's need over NominalEpochSeconds), clamped to
// the cap. Zero while emission is disabled. Read only: it writes nothing and
// is what the light node module sizes its expected inflow by
// (lightnode-reward-streaming).
func (k Keeper) NominalEpochEmission(ctx sdk.Context) math.Int {
	params := k.GetParams(ctx)
	if !params.Enabled {
		return math.ZeroInt()
	}
	info := k.GetEpochInfo(ctx)
	if TargetAPYEnabled != nil && TargetAPYEnabled(ctx) && params.Mode() == types.EmissionModeTargetAPY {
		return k.targetAPYEmissionFor(ctx, params, info, params.NominalEpochSeconds())
	}
	if params.Mode() == types.EmissionModeFixed {
		return params.EpochEmissionScaled(math.LegacyZeroDec(), math.ZeroInt(), info.TotalMinted, true)
	}
	scaled := EpochScalingEnabled != nil && EpochScalingEnabled(ctx)
	supply := math.ZeroInt()
	if k.bankKeeper != nil {
		supply = k.bankKeeper.GetSupply(ctx, "uqor").Amount
	}
	return params.EpochEmissionScaled(k.GetCurrentInflationRate(ctx), supply, info.TotalMinted, scaled)
}
