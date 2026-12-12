package stakingtier

import (
	"cosmossdk.io/log"
	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"

	"github.com/qorechain/qorechain-core/x/stakingtier/keeper"
	"github.com/qorechain/qorechain-core/x/stakingtier/types"
)

// keeperAdapter wraps the concrete keeper to satisfy StakingTierKeeper.
type keeperAdapter struct{ k keeper.Keeper }

func (a *keeperAdapter) Logger() log.Logger                     { return a.k.Logger() }
func (a *keeperAdapter) GetParams(ctx sdk.Context) types.Params { return a.k.GetParams(ctx) }
func (a *keeperAdapter) SetParams(ctx sdk.Context, p types.Params) error {
	return a.k.SetParams(ctx, p)
}
func (a *keeperAdapter) GetPool(ctx sdk.Context) types.Pool { return a.k.GetPool(ctx) }
func (a *keeperAdapter) CheckStakingMsg(ctx sdk.Context, msg sdk.Msg) error {
	return a.k.CheckStakingMsg(ctx, msg)
}
func (a *keeperAdapter) MempoolCheckStakingMsg(ctx sdk.Context, msg sdk.Msg) error {
	return a.k.MempoolCheckStakingMsg(ctx, msg)
}
func (a *keeperAdapter) SettleEpochBonus(ctx sdk.Context, baseEmission, mintable math.Int, capped bool, maxPeriodSeconds int64,
	mint func(sdk.Context, math.Int) error) (math.Int, error) {
	return a.k.SettleEpochBonus(ctx, baseEmission, mintable, capped, maxPeriodSeconds, mint)
}
func (a *keeperAdapter) InitGenesis(ctx sdk.Context, gs types.GenesisState) { a.k.InitGenesis(ctx, gs) }
func (a *keeperAdapter) ExportGenesis(ctx sdk.Context) *types.GenesisState {
	return a.k.ExportGenesis(ctx)
}

// Concrete returns the full keeper behind a StakingTierKeeper of the full
// build, for tests and wiring that need more than the interface.
func Concrete(k StakingTierKeeper) (keeper.Keeper, bool) {
	a, ok := k.(*keeperAdapter)
	if !ok {
		return keeper.Keeper{}, false
	}
	return a.k, true
}

// RealNewStakingTierKeeper creates the real keeper over the host store (the
// x/inflation store; see types.HostStoreKey).
func RealNewStakingTierKeeper(storeKey storetypes.StoreKey, bank keeper.BankKeeper, staking keeper.StakingKeeper,
	lightnode keeper.LightNodeReader, license keeper.LicenseReader, burn keeper.BurnKeeper, logger log.Logger,
) StakingTierKeeper {
	return &keeperAdapter{k: keeper.NewKeeper(storeKey, bank, staking, lightnode, license, burn, logger)}
}

// RealNewAppModule creates the real stakingtier AppModule.
func RealNewAppModule(k StakingTierKeeper) module.AppModule {
	adapter, ok := k.(*keeperAdapter)
	if !ok {
		panic("StakingTierKeeper must be a keeperAdapter")
	}
	return NewAppModule(adapter.k)
}

// CanonicalizeLockAddresses is the v3.2.9 upgrade step of
// canonical-message-addresses (keeper.CanonicalizeLockAddresses).
func (a *keeperAdapter) CanonicalizeLockAddresses(ctx sdk.Context) int {
	return a.k.CanonicalizeLockAddresses(ctx)
}
