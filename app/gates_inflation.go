package app

import (
	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	inflationkeeper "github.com/qorechain/qorechain-core/x/inflation/keeper"
	pqctypes "github.com/qorechain/qorechain-core/x/pqc/types"
	stakingtiermod "github.com/qorechain/qorechain-core/x/stakingtier"
)

// wireInflationGates connects the x/inflation behaviour switches to the
// protocol-feature record. Each answers per block from state, so every node
// switches at the same height and blocks below it replay the earlier code.
func (app *QoreChainApp) wireInflationGates() {
	on := app.feature(pqctypes.FeatureStakingTierSettleWorkBound)
	// Our own modules with block-level behaviour changes in this release. They
	// are gated for the same reason as the dependency patches: a follower on
	// this binary below the plan height must compute the same state as the
	// validators on the previous one (measured on diana, block 5651010: the
	// ungated epoch emission and staker share diverged the app hash).
	inflationkeeper.EpochScalingEnabled = app.feature(pqctypes.FeatureInflationEpochScaling)
	inflationkeeper.YearByEpochLengthEnabled = app.feature(pqctypes.FeatureInflationYearByEpochLength)
	inflationkeeper.EmissionCapGuardEnabled = app.feature(pqctypes.FeatureInflationEmissionCapGuard)
	inflationkeeper.StakingTiersEnabled = app.feature(pqctypes.FeatureStakingTiers)
	inflationkeeper.TargetAPYEnabled = app.feature(pqctypes.FeatureInflationTargetAPY)
	inflationkeeper.BondedTokens = func(ctx sdk.Context) math.Int {
		if app.StakingKeeper == nil {
			return math.ZeroInt()
		}
		bonded, err := app.StakingKeeper.TotalBondedTokens(ctx)
		if err != nil {
			return math.ZeroInt()
		}
		return bonded
	}
	// The share of a minted coin that reaches stakers: x/burn sends
	// validator_share to x/distribution (validators and their delegators) and
	// staker_share to the stakers; 0.37 + 0.10 = 0.47 today.
	inflationkeeper.StakerReach = func(ctx sdk.Context) math.LegacyDec {
		if app.BurnKeeper == nil {
			return math.LegacyZeroDec()
		}
		p := app.BurnKeeper.GetParams(ctx)
		if p.ValidatorShare.IsNil() || p.StakerShare.IsNil() {
			return math.LegacyZeroDec()
		}
		return p.ValidatorShare.Add(p.StakerShare)
	}
	inflationkeeper.SettleStakingBonus = func(ctx sdk.Context, baseEmission, mintable math.Int, capped bool,
		maxPeriodSeconds int64, mint func(sdk.Context, math.Int) error) (math.Int, error) {
		if app.StakingTierKeeper == nil {
			return math.ZeroInt(), nil
		}
		return app.StakingTierKeeper.SettleEpochBonus(ctx, baseEmission, mintable, capped, maxPeriodSeconds, mint)
	}
	inflationkeeper.StakingBonusRoundPending = func(ctx sdk.Context) bool {
		if app.StakingTierKeeper == nil || !on(ctx) {
			return false
		}
		k, ok := stakingtiermod.Concrete(app.StakingTierKeeper)
		if !ok {
			return false
		}
		_, pending := k.GetSettleRound(ctx)
		return pending
	}
	inflationkeeper.ContinueStakingBonus = func(ctx sdk.Context, mintable math.Int, capped bool,
		mint func(sdk.Context, math.Int) error) (math.Int, error) {
		if app.StakingTierKeeper == nil {
			return math.ZeroInt(), nil
		}
		k, ok := stakingtiermod.Concrete(app.StakingTierKeeper)
		if !ok {
			return math.ZeroInt(), nil
		}
		return k.ContinueEpochBonus(ctx, mintable, capped, mint)
	}
}
