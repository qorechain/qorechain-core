package keeper

import (
	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/burn/types"
)

// The failed_tx burn channel. failed_tx_burn_rate existed and
// was validated, but nothing recorded which fees came from failed transactions,
// so it was never applied: burns_by_source.failed_tx stayed at zero on mainnet.
//
// The ante handler adds each delivered transaction's fee to a per-block
// accumulator (RecordTxFee) and the post handler removes it again when the
// messages succeeded (ReleaseTxFee). baseapp keeps the post handler's writes
// only for a successful transaction, so at EndBlock the accumulator holds the
// fees of exactly the transactions that failed. DistributeFees burns
// failed_tx_burn_rate of that amount as its own channel before the usual split.

// FailedTxBurnEnabled answers, per block and from chain state, whether the
// failed_tx channel runs (FeatureBurnFailedTx, v3.2.2). Unset or false is the
// historical behaviour: no accumulator, the historical split. Wired by the
// application to the protocol-feature record.
var FailedTxBurnEnabled func(ctx sdk.Context) bool

func failedTxBurnOn(ctx sdk.Context) bool {
	return FailedTxBurnEnabled != nil && FailedTxBurnEnabled(ctx)
}

// offMeter returns the context used for the accumulator: its reads and writes
// happen inside transaction execution and must not change gas_used, which
// would make a wallet's estimate wrong and differ from the gas a user paid for.
func offMeter(ctx sdk.Context) sdk.Context {
	return ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
}

func (k Keeper) getFailedTxFees(ctx sdk.Context) math.Int {
	bz := ctx.KVStore(k.storeKey).Get(types.BlockFailedFeesKey)
	if bz == nil {
		return math.ZeroInt()
	}
	v, ok := math.NewIntFromString(string(bz))
	if !ok || v.IsNegative() {
		return math.ZeroInt()
	}
	return v
}

func (k Keeper) setFailedTxFees(ctx sdk.Context, v math.Int) {
	store := ctx.KVStore(k.storeKey)
	if !v.IsPositive() {
		store.Delete(types.BlockFailedFeesKey)
		return
	}
	store.Set(types.BlockFailedFeesKey, []byte(v.String()))
}

// RecordTxFee adds a delivered transaction's fee to the block's accumulator.
// It reports false, and writes nothing, while the channel is off.
func (k Keeper) RecordTxFee(ctx sdk.Context, fee math.Int) bool {
	if fee.IsNil() || !fee.IsPositive() || !failedTxBurnOn(ctx) {
		return false
	}
	free := offMeter(ctx)
	k.setFailedTxFees(free, k.getFailedTxFees(free).Add(fee))
	return true
}

// ReleaseTxFee takes a successful transaction's fee back out of the
// accumulator. It is only reached for a fee RecordTxFee recorded.
func (k Keeper) ReleaseTxFee(ctx sdk.Context, fee math.Int) {
	if fee.IsNil() || !fee.IsPositive() {
		return
	}
	free := offMeter(ctx)
	cur := k.getFailedTxFees(free)
	if cur.LT(fee) {
		// Cannot happen when ante and post agree; never go negative.
		cur = fee
	}
	k.setFailedTxFees(free, cur.Sub(fee))
}

// consumeFailedTxFees returns the block's failed-transaction fees and empties
// the accumulator.
func (k Keeper) consumeFailedTxFees(ctx sdk.Context) math.Int {
	v := k.getFailedTxFees(ctx)
	ctx.KVStore(k.storeKey).Delete(types.BlockFailedFeesKey)
	return v
}

// shareOf is amount * rate, truncated.
func shareOf(amount math.Int, rate math.LegacyDec) math.Int {
	if rate.IsNil() || !rate.IsPositive() || !amount.IsPositive() {
		return math.ZeroInt()
	}
	return math.LegacyNewDecFromInt(amount).Mul(rate).TruncateInt()
}

// burnFailedTxShare burns failed_tx_burn_rate of this block's failed-tx fees
// (bounded by what fee_collector holds) under the failed_tx source, and returns
// the amount it took out of fee_collector, zero if it moved nothing.
func (k Keeper) burnFailedTxShare(ctx sdk.Context, params types.Params, failedFees, available math.Int) math.Int {
	failed := failedFees
	if failed.GT(available) {
		failed = available
	}
	extra := shareOf(failed, params.FailedTxBurnRate)
	if !extra.IsPositive() {
		return math.ZeroInt()
	}
	coins := sdk.NewCoins(sdk.NewCoin(types.BondDenom, extra))
	if err := k.bankKeeper.SendCoinsFromModuleToModule(ctx, "fee_collector", types.ModuleName, coins); err != nil {
		k.logger.Warn("failed_tx burn: failed to move fees to the burn module", "error", err)
		return math.ZeroInt()
	}
	if err := k.BurnFromSource(ctx, types.BurnSourceFailedTx, extra, ""); err != nil {
		k.logger.Warn("failed_tx burn: failed to burn", "error", err)
	}
	return extra
}
