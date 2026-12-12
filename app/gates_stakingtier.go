package app

import (
	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	pqctypes "github.com/qorechain/qorechain-core/x/pqc/types"
	stakingtierkeeper "github.com/qorechain/qorechain-core/x/stakingtier/keeper"
)

// wireStakingTierGates connects the x/stakingtier behaviour switches to the
// protocol-feature record. Each answers per block from state, so every node
// switches at the same height and blocks below it replay the earlier code.
func (app *QoreChainApp) wireStakingTierGates() {
	stakingtierkeeper.Enabled = app.feature(pqctypes.FeatureStakingTiers)
	stakingtierkeeper.ExpiredLockOwnSharesEnabled = app.feature(pqctypes.FeatureStakingTierExpiredLockOwnShares)
	stakingtierkeeper.BaseNetOfCommunityTaxEnabled = app.feature(pqctypes.FeatureStakingTierBaseNetOfCommunityTax)
	stakingtierkeeper.CommunityTax = func(ctx sdk.Context) math.LegacyDec {
		tax, err := app.DistrKeeper.GetCommunityTax(ctx)
		if err != nil || tax.IsNil() {
			return math.LegacyZeroDec()
		}
		return tax
	}
	stakingtierkeeper.SettleWorkBoundEnabled = app.feature(pqctypes.FeatureStakingTierSettleWorkBound)
	// The light node bonus applies the heartbeat overdue rule
	// itself while x/lightnode checks heartbeats from a cursor.
	stakingtierkeeper.LightNodeOverdueRuleEnabled = app.feature(pqctypes.FeatureLightNodeHeartbeatCursor)
	// Addresses from messages in canonical form (x/stakingtier, x/license;
	// x/pqc reads the switch itself).
	stakingtierkeeper.CanonicalAddresses = app.feature(pqctypes.FeatureCanonicalMessageAddresses)
	// An early unlock respects the same operating floor of the
	// operator self-bond that the staking admission rule enforces for
	// undelegations and redelegations.
	stakingtierkeeper.UnlockEarlySelfBondFloor = func(ctx sdk.Context) (math.Int, bool) {
		if !app.PQCKeeper.ProtocolFeatureEnabled(ctx, pqctypes.FeatureStakingTierUnlockEarlySelfBondFloor) {
			return math.Int{}, false
		}
		return MinValidatorSelfBond, true
	}
	// A new lock ends on the target month's last day when its
	// start day does not exist in it, instead of rolling into the next month.
	stakingtierkeeper.LockEndClampedEnabled = app.feature(pqctypes.FeatureStakingTierLockEndClamped)
}
