package app

import (
	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	ammmod "github.com/qorechain/qorechain-core/x/amm"
	ammkeeper "github.com/qorechain/qorechain-core/x/amm/keeper"
	burntypes "github.com/qorechain/qorechain-core/x/burn/types"
	pqctypes "github.com/qorechain/qorechain-core/x/pqc/types"
)

// wireAMMGates connects the x/amm behaviour switches to the
// protocol-feature record. Each answers per block from state, so every node
// switches at the same height and blocks below it replay the earlier code.
func (app *QoreChainApp) wireAMMGates() {
	// v3.2.2 AMM fixes. The AMM keeper treats an
	// unwired switch as on, so these assignments are what keeps the historical
	// behaviour below the plan height.
	ammkeeper.SwapIntegrityEnabled = app.feature(pqctypes.FeatureAMMSwapIntegrity)
	ammkeeper.ProtocolFeeEnabled = app.feature(pqctypes.FeatureAMMProtocolFee)
	ammkeeper.SwapImpactCapEnabled = app.feature(pqctypes.FeatureAMMSwapImpactCap)
	// The protocol share of AMM fees is split with the block's fees by x/burn,
	// which records its burned part under BurnSourceAMM; the pool creation fee
	// is burned through x/burn for the same attribution. The AMM keeper holds
	// no burn keeper, so it gets these two calls instead.
	if rec, ok := app.BurnKeeper.(interface {
		RecordAMMProtocolFee(ctx sdk.Context, amount math.Int) error
	}); ok {
		ammkeeper.RecordProtocolFee = rec.RecordAMMProtocolFee
	}
	ammkeeper.BurnPoolCreationFee = func(ctx sdk.Context, amount math.Int) error {
		return app.BurnKeeper.BurnFromSource(ctx, burntypes.BurnSourceAMM, amount, "")
	}
	ammkeeper.EndBlockBoundEnabled = app.feature(pqctypes.FeatureAMMEndBlockBound)
	ammkeeper.SendEnabledGateEnabled = app.feature(pqctypes.FeatureAMMRespectsSendEnabled)
	ammmod.UpdateParamsEnabled = app.feature(pqctypes.FeatureAMMGovParams)
	// AMM end-of-block average price range guard.
	ammkeeper.WAPRangeGuardEnabled = app.feature(pqctypes.FeatureAMMWAPRangeGuard)
	// A stable_swap pool needs denoms of equal decimals.
	ammkeeper.StablePoolEqualDecimalsEnabled = app.feature(pqctypes.FeatureAMMStablePoolEqualDecimals)
}
