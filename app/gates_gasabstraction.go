package app

import (
	gakeeper "github.com/qorechain/qorechain-core/x/gasabstraction/keeper"
	gatypes "github.com/qorechain/qorechain-core/x/gasabstraction/types"
	pqctypes "github.com/qorechain/qorechain-core/x/pqc/types"
)

// wireGasAbstractionGates connects the x/gasabstraction behaviour switches to the
// protocol-feature record. Each answers per block from state, so every node
// switches at the same height and blocks below it replay the earlier code.
func (app *QoreChainApp) wireGasAbstractionGates() {
	// Fee conversion: the float's refill and the config and funding messages; the ante path reads the switch itself.
	gakeeper.ConversionEnabled = app.feature(pqctypes.FeatureGasAbstractionFees)
	// The ConversionRate query refuses a pool that the fee
	// path refuses (only constant_product pools price fees).
	gakeeper.PoolTypePricingEnabled = app.feature(pqctypes.FeatureGasAbstractionPoolTypePricing)
	gakeeper.UniqueDenomsEnabled = app.feature(pqctypes.FeatureGasAbstractionUniqueDenoms)
	gatypes.DepthAgeGateEnabled = app.feature(pqctypes.FeatureGasAbstractionDepthAgeGate)
}
