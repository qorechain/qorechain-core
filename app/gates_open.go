package app

import (
	sdk "github.com/cosmos/cosmos-sdk/types"

	pqckeeper "github.com/qorechain/qorechain-core/x/pqc/keeper"
)

// feature answers whether a protocol feature is on at the height of ctx.
func (app *QoreChainApp) feature(name string) func(sdk.Context) bool {
	return func(ctx sdk.Context) bool { return app.PQCKeeper.ProtocolFeatureEnabled(ctx, name) }
}

// wireModuleSwitches connects the behaviour switches of the modules whose
// implementation is in this repository. It runs in every build.
func (app *QoreChainApp) wireModuleSwitches() {
	app.wireStakingTierGates()
	app.wireAMMGates()
	app.wireLightNodeGates()
	app.wireBurnGates()
	app.wireInflationGates()
	app.wireGasAbstractionGates()
	app.wirePQCReaders()
}

// wirePQCReaders lets the PQC account query show the auth account's classical
// key when a registration stored none. Query only.
func (app *QoreChainApp) wirePQCReaders() {
	if r, ok := app.PQCKeeper.(interface {
		SetAccountReader(pqckeeper.AccountPubKeyReader)
	}); ok {
		r.SetAccountReader(app.AccountKeeper)
	}
}
