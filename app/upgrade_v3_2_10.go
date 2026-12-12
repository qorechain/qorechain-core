package app

import (
	"context"

	upgradetypes "cosmossdk.io/x/upgrade/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"

	pqctypes "github.com/qorechain/qorechain-core/x/pqc/types"
)

// UpgradeNameV3_2_10 is the coordinated governance upgrade for the release
// that enables ReleaseV3_2_10ProtocolFeatures.
const UpgradeNameV3_2_10 = "v3.2.10"

// upgradeV3_2_10 is the v3.2.10 release handler. It runs once, at the plan
// height, on every node: it refuses unless v3.2.9 is in the chain's state
// (requirePriorRelease), then enables the release's switches. It migrates no
// state; every switch acts on what happens from the plan height on.
func (app *QoreChainApp) upgradeV3_2_10(ctx context.Context, _ upgradetypes.Plan, fromVM module.VersionMap) (module.VersionMap, error) {
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	if err := app.requirePriorRelease(sdkCtx, UpgradeNameV3_2_9, pqctypes.ReleaseV3_2_9ProtocolFeatures); err != nil {
		return fromVM, err
	}
	for _, f := range pqctypes.ReleaseV3_2_10ProtocolFeatures {
		if err := app.PQCKeeper.EnableProtocolFeature(sdkCtx, f); err != nil {
			return fromVM, err
		}
	}
	return mergeMissingModuleVersions(fromVM, app.ModuleManager.GetVersionMap()), nil
}
