package amm

import (
	"cosmossdk.io/log"
	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"

	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"

	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"

	"github.com/qorechain/qorechain-core/x/amm/keeper"
	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
)

// keeperAdapter wraps the concrete keeper.Keeper to satisfy the AMMKeeper
// interface (declared in this same package — interfaces.go).
type keeperAdapter struct {
	k keeper.Keeper
}

func (a *keeperAdapter) Logger() log.Logger                        { return a.k.Logger() }
func (a *keeperAdapter) GetParams(ctx sdk.Context) ammtypes.Params { return a.k.GetParams(ctx) }
func (a *keeperAdapter) SetParams(ctx sdk.Context, p ammtypes.Params) error {
	return a.k.SetParams(ctx, p)
}

func (a *keeperAdapter) CreatePool(ctx sdk.Context, msg ammtypes.MsgCreatePool) (ammtypes.Pool, math.Int, error) {
	return a.k.CreatePool(ctx, msg)
}
func (a *keeperAdapter) GetPool(ctx sdk.Context, id uint64) (ammtypes.Pool, bool) {
	return a.k.GetPool(ctx, id)
}
func (a *keeperAdapter) GetPoolByDenoms(ctx sdk.Context, x, y string) (ammtypes.Pool, bool) {
	return a.k.GetPoolByDenoms(ctx, x, y)
}
func (a *keeperAdapter) GetAllPools(ctx sdk.Context) []ammtypes.Pool { return a.k.GetAllPools(ctx) }
func (a *keeperAdapter) PausePool(ctx sdk.Context, msg ammtypes.MsgPausePool) error {
	return a.k.PausePool(ctx, msg)
}
func (a *keeperAdapter) ResumePool(ctx sdk.Context, msg ammtypes.MsgResumePool) error {
	return a.k.ResumePool(ctx, msg)
}

func (a *keeperAdapter) AddLiquidity(ctx sdk.Context, msg ammtypes.MsgAddLiquidity) (math.Int, error) {
	return a.k.AddLiquidity(ctx, msg)
}
func (a *keeperAdapter) RemoveLiquidity(ctx sdk.Context, msg ammtypes.MsgRemoveLiquidity) (sdk.Coin, sdk.Coin, error) {
	return a.k.RemoveLiquidity(ctx, msg)
}
func (a *keeperAdapter) SwapExactIn(ctx sdk.Context, msg ammtypes.MsgSwapExactIn) (math.Int, error) {
	return a.k.SwapExactIn(ctx, msg)
}
func (a *keeperAdapter) SwapExactOut(ctx sdk.Context, msg ammtypes.MsgSwapExactOut) (math.Int, error) {
	return a.k.SwapExactOut(ctx, msg)
}

func (a *keeperAdapter) GetLPBalance(ctx sdk.Context, poolID uint64, holder sdk.AccAddress) math.Int {
	return a.k.GetLPBalance(ctx, poolID, holder)
}
func (a *keeperAdapter) GetLPSupply(ctx sdk.Context, poolID uint64) math.Int {
	return a.k.GetLPSupply(ctx, poolID)
}

func (a *keeperAdapter) QuoteExactIn(ctx sdk.Context, poolID uint64, denomIn string, amountIn math.Int) (math.Int, math.Int, error) {
	return a.k.QuoteExactIn(ctx, poolID, denomIn, amountIn)
}
func (a *keeperAdapter) QuoteExactOut(ctx sdk.Context, poolID uint64, denomOut string, amountOut math.Int) (math.Int, math.Int, error) {
	return a.k.QuoteExactOut(ctx, poolID, denomOut, amountOut)
}

func (a *keeperAdapter) SwapFromEVM(ctx sdk.Context, from sdk.AccAddress, denomIn string, amountIn math.Int, denomOut string, minOut math.Int) (math.Int, error) {
	return a.k.SwapFromEVM(ctx, from, denomIn, amountIn, denomOut, minOut)
}

func (a *keeperAdapter) SuggestRoute(ctx sdk.Context, denomIn, denomOut string, amount math.Int) ammtypes.RouteSuggestion {
	return a.k.SuggestRoute(ctx, denomIn, denomOut, amount)
}

func (a *keeperAdapter) EndBlock(ctx sdk.Context) error { return a.k.EndBlock(ctx) }

func (a *keeperAdapter) InitGenesis(ctx sdk.Context, gs ammtypes.GenesisState) {
	a.k.InitGenesis(ctx, gs)
}
func (a *keeperAdapter) ExportGenesis(ctx sdk.Context) *ammtypes.GenesisState {
	return a.k.ExportGenesis(ctx)
}

// RealNewAMMKeeper constructs the production AMM keeper wrapped in the adapter.
func RealNewAMMKeeper(cdc codec.Codec, storeKey storetypes.StoreKey, bank bankkeeper.BaseKeeper, logger log.Logger) AMMKeeper {
	k := keeper.NewKeeper(cdc, storeKey, bank, logger)
	return &keeperAdapter{k: k}
}

// RealNewAMMAppModule constructs the production AppModule.
func RealNewAMMAppModule(k AMMKeeper) module.AppModule {
	return NewAppModule(k)
}

// Price impact on quotes (v3.2.2): the optional ImpactQuoter interface.
func (a *keeperAdapter) QuoteExactInWithImpact(ctx sdk.Context, poolID uint64, denomIn string, amountIn math.Int) (math.Int, math.Int, uint32, error) {
	return a.k.QuoteExactInWithImpact(ctx, poolID, denomIn, amountIn)
}
func (a *keeperAdapter) QuoteExactOutWithImpact(ctx sdk.Context, poolID uint64, denomOut string, amountOut math.Int) (math.Int, math.Int, uint32, error) {
	return a.k.QuoteExactOutWithImpact(ctx, poolID, denomOut, amountOut)
}

var _ ImpactQuoter = (*keeperAdapter)(nil)
