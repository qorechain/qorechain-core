package keeper

import (
	"testing"

	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"

	"github.com/qorechain/qorechain-core/x/burn/types"
)

// FeatureBurnFailedTx.

func withFailedTxBurn(t *testing.T, on bool) {
	t.Helper()
	prev := FailedTxBurnEnabled
	FailedTxBurnEnabled = func(sdk.Context) bool { return on }
	t.Cleanup(func() { FailedTxBurnEnabled = prev })
}

func feeCollector() sdk.AccAddress { return authtypes.NewModuleAddress("fee_collector") }

// Off: nothing is recorded, the accumulator is never read, and the split is the
// historical 30/20/10/3 of the whole balance.
func TestDistributeFeesSwitchOffIsHistorical(t *testing.T) {
	withFailedTxBurn(t, false)
	k, ctx, bank := setupBurnKeeperWithLiability(t, math.ZeroInt())
	if k.RecordTxFee(ctx, math.NewInt(500)) {
		t.Fatal("recorded a fee with the switch off")
	}
	if ctx.KVStore(k.storeKey).Has(types.BlockFailedFeesKey) {
		t.Fatal("accumulator written with the switch off")
	}
	bank.set(feeCollector(), math.NewInt(10_000))
	if err := k.DistributeFees(ctx); err != nil {
		t.Fatal(err)
	}
	stats := k.GetBurnStats(ctx)
	if !stats.TotalBurned.Equal(math.NewInt(3_000)) {
		t.Fatalf("burned %s, want 3000", stats.TotalBurned)
	}
	if v, ok := stats.BurnsBySource[types.BurnSourceFailedTx]; ok && !v.IsZero() {
		t.Fatalf("failed_tx burn %s with the switch off", v)
	}
	if got := bank.get(authtypes.NewModuleAddress("protocolpool").String()); !got.Equal(math.NewInt(2_000)) {
		t.Fatalf("treasury got %s, want 2000", got)
	}
}

// On: 10% of the failed transactions' fees is burned under failed_tx first, and
// the remainder of the balance is split as usual.
func TestDistributeFeesBurnsFailedTxShare(t *testing.T) {
	withFailedTxBurn(t, true)
	k, ctx, bank := setupBurnKeeperWithLiability(t, math.ZeroInt())

	// Three transactions: two succeed (their fees released), one fails.
	for _, fee := range []int64{4_000, 1_000, 5_000} {
		if !k.RecordTxFee(ctx, math.NewInt(fee)) {
			t.Fatal("fee not recorded with the switch on")
		}
	}
	k.ReleaseTxFee(ctx, math.NewInt(4_000))
	k.ReleaseTxFee(ctx, math.NewInt(5_000))
	if got := k.getFailedTxFees(ctx); !got.Equal(math.NewInt(1_000)) {
		t.Fatalf("accumulator %s, want 1000", got)
	}

	bank.set(feeCollector(), math.NewInt(10_000))
	if err := k.DistributeFees(ctx); err != nil {
		t.Fatal(err)
	}
	stats := k.GetBurnStats(ctx)
	failed := stats.BurnsBySource[types.BurnSourceFailedTx]
	if !failed.Equal(math.NewInt(100)) {
		t.Fatalf("failed_tx burn %s, want 100 (10%% of 1000)", failed)
	}
	// 9,900 left: 30% burned as gas fee, 20% to the treasury.
	if gas := stats.BurnsBySource[types.BurnSourceGasFee]; !gas.Equal(math.NewInt(2_970)) {
		t.Fatalf("gas_fee burn %s, want 2970", gas)
	}
	if got := bank.get(authtypes.NewModuleAddress("protocolpool").String()); !got.Equal(math.NewInt(1_980)) {
		t.Fatalf("treasury got %s, want 1980", got)
	}
	if ctx.KVStore(k.storeKey).Has(types.BlockFailedFeesKey) {
		t.Fatal("accumulator not emptied at the end of the block")
	}
}

// The accumulator never exceeds what fee_collector holds, and it is emptied even
// in a block where there is nothing to distribute.
func TestFailedTxShareBoundedAndReset(t *testing.T) {
	withFailedTxBurn(t, true)
	k, ctx, bank := setupBurnKeeperWithLiability(t, math.ZeroInt())
	k.RecordTxFee(ctx, math.NewInt(50_000))
	bank.set(feeCollector(), math.NewInt(1_000))
	if err := k.DistributeFees(ctx); err != nil {
		t.Fatal(err)
	}
	if failed := k.GetBurnStats(ctx).BurnsBySource[types.BurnSourceFailedTx]; !failed.Equal(math.NewInt(100)) {
		t.Fatalf("failed_tx burn %s, want 100 (bounded by the 1000 held)", failed)
	}

	k.RecordTxFee(ctx, math.NewInt(70))
	bank.set(feeCollector(), math.ZeroInt())
	if err := k.DistributeFees(ctx); err != nil {
		t.Fatal(err)
	}
	if ctx.KVStore(k.storeKey).Has(types.BlockFailedFeesKey) {
		t.Fatal("accumulator carried into the next block")
	}
}

// Recording and releasing run inside transaction execution and must not
// consume gas.
func TestFailedFeeAccumulatorIsOffTheGasMeter(t *testing.T) {
	withFailedTxBurn(t, true)
	k, ctx, _ := setupBurnKeeperWithLiability(t, math.ZeroInt())
	meter := storetypes.NewGasMeter(1_000_000)
	ctx = ctx.WithGasMeter(meter)
	k.RecordTxFee(ctx, math.NewInt(9))
	k.ReleaseTxFee(ctx, math.NewInt(9))
	if meter.GasConsumed() != 0 {
		t.Fatalf("consumed %d gas", meter.GasConsumed())
	}
}
