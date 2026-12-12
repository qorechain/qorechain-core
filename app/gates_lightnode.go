package app

import (
	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	lightnodekeeper "github.com/qorechain/qorechain-core/x/lightnode/keeper"
	pqctypes "github.com/qorechain/qorechain-core/x/pqc/types"
)

// nominalEpochEmitter is the inflation keeper's read-only estimate of one
// epoch's emission.
type nominalEpochEmitter interface {
	NominalEpochEmission(ctx sdk.Context) math.Int
}

// wireLightNodeGates connects the x/lightnode behaviour switches to the
// protocol-feature record. Each answers per block from state, so every node
// switches at the same height and blocks below it replay the earlier code.
func (app *QoreChainApp) wireLightNodeGates() {
	lightnodekeeper.MonthlyCapEnabled = app.feature(pqctypes.FeatureLightnodeMonthlyCap)
	lightnodekeeper.RegistrationWindowEnabled = app.feature(pqctypes.FeatureLightnodeRegistrationWindow)
	lightnodekeeper.MonthlyElapsedClampEnabled = app.feature(pqctypes.FeatureLightnodeMonthlyElapsedClamp)
	// Bounded heartbeat grace check per block.
	lightnodekeeper.HeartbeatCursorEnabled = app.feature(pqctypes.FeatureLightNodeHeartbeatCursor)
	lightnodekeeper.RewardStreamingEnabled = app.feature(pqctypes.FeatureLightnodeRewardStreaming)
	lightnodekeeper.EpochInflow = func(ctx sdk.Context) (math.Int, int64) {
		if app.InflationKeeper == nil || app.BurnKeeper == nil {
			return math.ZeroInt(), 0
		}
		ip := app.InflationKeeper.GetParams(ctx)
		bp := app.BurnKeeper.GetParams(ctx)
		if !ip.Enabled || !bp.Enabled || ip.EpochLength <= 0 || bp.LightNodeShare.IsNil() {
			return math.ZeroInt(), 0
		}
		e, ok := app.InflationKeeper.(nominalEpochEmitter)
		if !ok {
			return math.ZeroInt(), 0
		}
		emission := e.NominalEpochEmission(ctx)
		return bp.LightNodeShare.MulInt(emission).TruncateInt(), ip.EpochLength
	}
}
