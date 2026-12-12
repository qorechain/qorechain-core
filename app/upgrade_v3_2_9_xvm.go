package app

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// The v3.2.9 cross-VM test-round release steps. Each runs once, at the plan
// height, after the release's switches are on; a build whose keepers lack
// the method (the public build's stubs) does nothing.

// legacyBridgeCloser is implemented by the full bridge keeper.
type legacyBridgeCloser interface {
	CloseLegacyOperationsV329(ctx sdk.Context) int
}

// queuedSVMCallFailer is implemented by the full cross-VM keeper.
type queuedSVMCallFailer interface {
	FailQueuedSVMCallsV329(ctx sdk.Context) int
}

// upgradeV3_2_9XVM closes the legacy bridge operations the lockdown leaves
// with no way to finish (withdrawals get their escrow back), and fails the
// calls into the SVM queued before crossvm-on-behalf-svm-refused (they may
// have been sent on an account's behalf). Neither exists on the live
// networks at the time of writing; the steps are there so nothing is left
// behind if one appears before the plan height.
func (app *QoreChainApp) upgradeV3_2_9XVM(ctx sdk.Context) {
	if b, ok := app.BridgeKeeper.(legacyBridgeCloser); ok {
		if n := b.CloseLegacyOperationsV329(ctx); n > 0 {
			app.Logger().Info("v3.2.9: closed legacy bridge operations", "count", n)
		}
	}
	if c, ok := app.CrossVMKeeper.(queuedSVMCallFailer); ok {
		if n := c.FailQueuedSVMCallsV329(ctx); n > 0 {
			app.Logger().Info("v3.2.9: failed queued calls into the SVM", "count", n)
		}
	}
}
