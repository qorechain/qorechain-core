package lightnode

import (
	"cosmossdk.io/log"
	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"

	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"

	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"
	stakingkeeper "github.com/cosmos/cosmos-sdk/x/staking/keeper"

	"github.com/qorechain/qorechain-core/x/lightnode/keeper"
	"github.com/qorechain/qorechain-core/x/lightnode/types"
)

// keeperAdapter wraps the concrete keeper.Keeper to satisfy the LightNodeKeeper interface.
type keeperAdapter struct {
	k keeper.Keeper
}

func (a *keeperAdapter) Logger() log.Logger                     { return a.k.Logger() }
func (a *keeperAdapter) GetParams(ctx sdk.Context) types.Params { return a.k.GetParams(ctx) }
func (a *keeperAdapter) SetParams(ctx sdk.Context, p types.Params) error {
	return a.k.SetParams(ctx, p)
}
func (a *keeperAdapter) RegisterLightNode(ctx sdk.Context, info types.LightNodeInfo) error {
	return a.k.RegisterLightNode(ctx, info)
}
func (a *keeperAdapter) DeregisterLightNode(ctx sdk.Context, address string) error {
	return a.k.DeregisterLightNode(ctx, address)
}
func (a *keeperAdapter) GetLightNode(ctx sdk.Context, address string) (types.LightNodeInfo, bool) {
	return a.k.GetLightNode(ctx, address)
}
func (a *keeperAdapter) GetAllLightNodes(ctx sdk.Context) []types.LightNodeInfo {
	return a.k.GetAllLightNodes(ctx)
}
func (a *keeperAdapter) GetLightNodesByStatus(ctx sdk.Context, status string) []types.LightNodeInfo {
	return a.k.GetLightNodesByStatus(ctx, status)
}
func (a *keeperAdapter) GetLightNodeCount(ctx sdk.Context) uint64 { return a.k.GetLightNodeCount(ctx) }
func (a *keeperAdapter) RecordHeartbeat(ctx sdk.Context, address string, height int64) error {
	return a.k.RecordHeartbeat(ctx, address, height)
}
func (a *keeperAdapter) DistributeRewards(ctx sdk.Context, totalBlockRewards math.Int) error {
	return a.k.DistributeRewards(ctx, totalBlockRewards)
}
func (a *keeperAdapter) EnsureRewardPoolInitialized(ctx sdk.Context) types.RewardPool {
	return a.k.EnsureRewardPoolInitialized(ctx)
}

// MigrateRewardStreaming is the one-off lightnode-reward-streaming step of the
// release upgrade handler (keeper/streaming.go).
func (a *keeperAdapter) MigrateRewardStreaming(ctx sdk.Context, excluded []string, capLiveHeight int64) (types.RewardStreamingMigration, error) {
	return a.k.MigrateRewardStreaming(ctx, excluded, capLiveHeight)
}
func (a *keeperAdapter) GetAccumulatedRewards(ctx sdk.Context, address string) math.Int {
	return a.k.GetAccumulatedRewards(ctx, address)
}
func (a *keeperAdapter) ClaimRewards(ctx sdk.Context, address string) (math.Int, error) {
	return a.k.ClaimRewards(ctx, address)
}
func (a *keeperAdapter) GetStats(ctx sdk.Context) types.LightNodeStats { return a.k.GetStats(ctx) }
func (a *keeperAdapter) InitGenesis(ctx sdk.Context, gs types.GenesisState) {
	a.k.InitGenesis(ctx, gs)
}
func (a *keeperAdapter) ExportGenesis(ctx sdk.Context) *types.GenesisState {
	return a.k.ExportGenesis(ctx)
}

// RealNewLightNodeKeeper creates the real light node keeper wrapped in an adapter.
func RealNewLightNodeKeeper(cdc codec.Codec, storeKey storetypes.StoreKey, bankKeeper bankkeeper.BaseKeeper, stakingKeeper *stakingkeeper.Keeper, licenseKeeper keeper.LicenseKeeper, logger log.Logger) LightNodeKeeper {
	k := keeper.NewKeeper(cdc, storeKey, bankKeeper, stakingKeeper, licenseKeeper, logger)
	return &keeperAdapter{k: k}
}

// RealNewAppModule creates the real lightnode AppModule.
func RealNewAppModule(k LightNodeKeeper) module.AppModule {
	adapter, ok := k.(*keeperAdapter)
	if !ok {
		panic("LightNodeKeeper must be a keeperAdapter")
	}
	return NewAppModule(adapter.k)
}
