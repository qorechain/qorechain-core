package app

import (
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"

	lightnodetypes "github.com/qorechain/qorechain-core/x/lightnode/types"
)

// lightnodeRewardStreamingMigrator is implemented by the full build's light
// node keeper: the one-off step of lightnode-reward-streaming that releases
// the reserved pool back into light node distribution and credits each
// active, eligible node retroactively for the time since the monthly cap went
// live, at the monthly cap prorated over that time and scaled by its uptime
// (keeper MigrateRewardStreaming). The exclusion list is
// lightnodetypes.RetroCreditExcluded. The per-node credit table the step
// will apply is published before the governance vote.
type lightnodeRewardStreamingMigrator interface {
	MigrateRewardStreaming(ctx sdk.Context, excluded []string, capLiveHeight int64) (lightnodetypes.RewardStreamingMigration, error)
}

// upgradeLightnodeRewardStreaming runs the light node reward streaming
// migration. It is self-contained, so moving the fix to another release is
// moving this call and V329LightnodeRewardFeatures together. It runs after
// the release's features are enabled; the keeper refuses nothing on a chain
// without registered nodes and is a no-op the second time (the pool records
// that it ran). The public build's stub keeper has no such step.
func (app *QoreChainApp) upgradeLightnodeRewardStreaming(ctx sdk.Context) error {
	m, ok := app.LightNodeKeeper.(lightnodeRewardStreamingMigrator)
	if !ok {
		return nil
	}
	// The height the monthly cap went live is the v3.2.3 plan height, read
	// from state (0 on a chain that never ran that upgrade). The keeper
	// checks it against its per-network anchor before using it.
	capLive, err := app.UpgradeKeeper.GetDoneHeight(ctx, UpgradeNameV3_2_3)
	if err != nil {
		return err
	}
	res, err := m.MigrateRewardStreaming(ctx, lightnodetypes.RetroCreditExcluded, capLive)
	if err != nil {
		return err
	}
	if res.Ran {
		ctx.Logger().Info("lightnode reward streaming: reserve released, retroactive credit applied",
			"released", res.Released.String(), "available", res.Available.String(),
			"credited", res.Credited.String(), "nodes", len(res.Nodes), "skipped", len(res.Skipped))
	}
	return nil
}

// requireLightnodeRewardStreamingCapability refuses to start a full build
// whose light node keeper lacks the migration step, as
// requireV329HandlerCapabilities does for the other v3.2.9 steps.
func requireLightnodeRewardStreamingCapability(lightnode any, fullBuild bool) {
	if !fullBuild {
		return
	}
	if _, ok := lightnode.(lightnodeRewardStreamingMigrator); !ok {
		panic(fmt.Sprintf("v3.2.9 release handler steps missing in the full build: light node keeper %T: MigrateRewardStreaming", lightnode))
	}
}
