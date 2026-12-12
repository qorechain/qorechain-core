package burn

import (
	"cosmossdk.io/log"
	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"

	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"

	"github.com/qorechain/qorechain-core/x/burn/keeper"
	"github.com/qorechain/qorechain-core/x/burn/types"
)

// keeperAdapter wraps the concrete keeper.Keeper to satisfy the BurnKeeper interface.
type keeperAdapter struct {
	k keeper.Keeper
}

func (a *keeperAdapter) Logger() log.Logger                     { return a.k.Logger() }
func (a *keeperAdapter) GetParams(ctx sdk.Context) types.Params { return a.k.GetParams(ctx) }
func (a *keeperAdapter) SetParams(ctx sdk.Context, p types.Params) error {
	return a.k.SetParams(ctx, p)
}
func (a *keeperAdapter) BurnFromSource(ctx sdk.Context, source types.BurnSource, amount math.Int, txHash string) error {
	return a.k.BurnFromSource(ctx, source, amount, txHash)
}
func (a *keeperAdapter) GetTotalBurned(ctx sdk.Context) math.Int      { return a.k.GetTotalBurned(ctx) }
func (a *keeperAdapter) GetBurnStats(ctx sdk.Context) types.BurnStats { return a.k.GetBurnStats(ctx) }
func (a *keeperAdapter) GetBurnRecords(ctx sdk.Context, limit int) []types.BurnRecord {
	return a.k.GetBurnRecords(ctx, limit)
}
func (a *keeperAdapter) DistributeFees(ctx sdk.Context) error  { return a.k.DistributeFees(ctx) }
func (a *keeperAdapter) IncrementBlockTxCount(ctx sdk.Context) { a.k.IncrementBlockTxCount(ctx) }
func (a *keeperAdapter) RecordTxFee(ctx sdk.Context, fee math.Int) bool {
	return a.k.RecordTxFee(ctx, fee)
}
func (a *keeperAdapter) ReleaseTxFee(ctx sdk.Context, fee math.Int) { a.k.ReleaseTxFee(ctx, fee) }
func (a *keeperAdapter) CheckMilestoneBurn(ctx sdk.Context, blockTxCount uint64) error {
	return a.k.CheckMilestoneBurn(ctx, blockTxCount)
}
func (a *keeperAdapter) GetMilestoneState(ctx sdk.Context) types.MilestoneState {
	return a.k.GetMilestoneState(ctx)
}
func (a *keeperAdapter) InitGenesis(ctx sdk.Context, gs types.GenesisState) { a.k.InitGenesis(ctx, gs) }
func (a *keeperAdapter) ExportGenesis(ctx sdk.Context) *types.GenesisState {
	return a.k.ExportGenesis(ctx)
}

// RealNewBurnKeeper creates the real burn keeper wrapped in an adapter.
// The bankKeeper parameter must satisfy the keeper.BankKeeper interface.
func RealNewBurnKeeper(cdc codec.Codec, storeKey storetypes.StoreKey, bankKeeper keeper.BankKeeper, distrLiability DistributionLiability, authority string, logger log.Logger) BurnKeeper {
	k := keeper.NewKeeper(cdc, storeKey, bankKeeper, distrLiability, authority, logger)
	return &keeperAdapter{k: k}
}

// RealNewAppModule creates the real burn AppModule.
func RealNewAppModule(k BurnKeeper) module.AppModule {
	adapter, ok := k.(*keeperAdapter)
	if !ok {
		panic("BurnKeeper must be a keeperAdapter")
	}
	return NewAppModule(adapter.k)
}

// Stranded staker share.
func (a *keeperAdapter) EnsureStrandedSnapshot(ctx sdk.Context) types.StrandedRewards {
	return a.k.EnsureStrandedSnapshot(ctx)
}
func (a *keeperAdapter) GetStrandedRewards(ctx sdk.Context) types.StrandedRewards {
	return a.k.GetStrandedRewards(ctx)
}
func (a *keeperAdapter) ReleaseStranded(ctx sdk.Context, amount math.Int, destination string) error {
	return a.k.ReleaseStranded(ctx, amount, destination)
}

// CorrectStrandedReserve is the v3.2.3 one-time correction of the stranded
// reserve. Like RecordAMMProtocolFee it is not part of the
// public BurnKeeper interface; the release handler finds it on the adapter.
func (a *keeperAdapter) CorrectStrandedReserve(ctx sdk.Context) (types.StrandedRewards, types.StrandedRewards, bool, error) {
	return a.k.CorrectStrandedReserve(ctx)
}

// RecordAMMProtocolFee is the AMM's protocol-fee attribution hook. It is not
// part of the public BurnKeeper interface; the application finds it on the
// adapter and hands it to the AMM keeper (app/deps_gates.go).
func (a *keeperAdapter) RecordAMMProtocolFee(ctx sdk.Context, amount math.Int) error {
	return a.k.RecordAMMProtocolFee(ctx, amount)
}
