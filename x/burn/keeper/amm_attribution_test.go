package keeper

import (
	"testing"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"

	"github.com/qorechain/qorechain-core/x/burn/types"
)

// splitFees funds the fee collector with `total` uqor, of which `amm` is
// recorded as AMM protocol fee, and runs the block's fee split.
func splitFees(t *testing.T, total, amm int64) (Keeper, sdk.Context, *bankStub) {
	t.Helper()
	prev := StakerShareToStakersEnabled
	StakerShareToStakersEnabled = func(sdk.Context) bool { return true }
	t.Cleanup(func() { StakerShareToStakersEnabled = prev })

	k, ctx, bank := setupBurnKeeperWithLiability(t, math.ZeroInt())
	if err := k.SetParams(ctx, types.DefaultParams()); err != nil {
		t.Fatal(err)
	}
	bank.set(authtypes.NewModuleAddress(authtypes.FeeCollectorName), math.NewInt(total))
	if amm > 0 {
		if err := k.RecordAMMProtocolFee(ctx, math.NewInt(amm)); err != nil {
			t.Fatal(err)
		}
	}
	if err := k.DistributeFees(ctx); err != nil {
		t.Fatal(err)
	}
	return k, ctx, bank
}

func bySource(k Keeper, ctx sdk.Context, s types.BurnSource) math.Int {
	v, ok := k.GetBurnStats(ctx).BurnsBySource[s]
	if !ok {
		return math.ZeroInt()
	}
	return v
}

// 1,000 uqor of AMM protocol fee among 10,000 uqor of fees: the burned part of
// the AMM share (300) is recorded under amm, the rest (2,700) under gas_fee;
// the coins move once, in the usual shares.
func TestDistributeFeesAttributesAMM(t *testing.T) {
	k, ctx, bank := splitFees(t, 10_000, 1_000)
	if got := bySource(k, ctx, types.BurnSourceAMM); !got.Equal(math.NewInt(300)) {
		t.Fatalf("amm burn %s, want 300", got)
	}
	if got := bySource(k, ctx, types.BurnSourceGasFee); !got.Equal(math.NewInt(2_700)) {
		t.Fatalf("gas_fee burn %s, want 2700", got)
	}
	if got := k.GetTotalBurned(ctx); !got.Equal(math.NewInt(3_000)) {
		t.Fatalf("total burned %s, want 3000", got)
	}
	if got := bank.get(authtypes.NewModuleAddress("protocolpool").String()); !got.Equal(math.NewInt(2_000)) {
		t.Fatalf("treasury got %s, want 2000 (once)", got)
	}
	if got := bank.get(authtypes.NewModuleAddress("lightnode").String()); !got.Equal(math.NewInt(300)) {
		t.Fatalf("light nodes got %s, want 300 (once)", got)
	}
	if !k.GetAMMPendingProtocolFee(ctx).IsZero() {
		t.Fatal("the AMM record was not consumed")
	}
}

// With no AMM record (every block below the v3.2.2 plan height) the split is
// what it always was: one gas_fee burn of the whole burn share, no amm entry,
// and no write for the record.
func TestDistributeFeesWithoutAMMUnchanged(t *testing.T) {
	k, ctx, _ := splitFees(t, 10_000, 0)
	if got := bySource(k, ctx, types.BurnSourceGasFee); !got.Equal(math.NewInt(3_000)) {
		t.Fatalf("gas_fee burn %s, want 3000", got)
	}
	if !bySource(k, ctx, types.BurnSourceAMM).IsZero() {
		t.Fatal("an amm burn appeared with no AMM fee")
	}
	if recs := k.GetBurnRecords(ctx, 10); len(recs) != 1 {
		t.Fatalf("%d burn records, want 1", len(recs))
	}
	if ctx.KVStore(k.storeKey).Has(types.AMMPendingProtocolFeeKey) {
		t.Fatal("the split wrote an AMM record")
	}
}

// Every fee in the collector is AMM protocol fee: the whole burn share is amm.
func TestDistributeFeesAllAMM(t *testing.T) {
	k, ctx, _ := splitFees(t, 1_000, 1_000)
	if got := bySource(k, ctx, types.BurnSourceAMM); !got.Equal(math.NewInt(300)) {
		t.Fatalf("amm burn %s, want 300", got)
	}
	if !bySource(k, ctx, types.BurnSourceGasFee).IsZero() {
		t.Fatal("a gas_fee burn was recorded")
	}
	if recs := k.GetBurnRecords(ctx, 10); len(recs) != 1 {
		t.Fatalf("%d burn records, want 1 (no zero gas_fee record)", len(recs))
	}
}

// Burn disabled: the split does not run, but the record is still consumed so it
// cannot be attributed to a later block's gas fees.
func TestDistributeFeesDisabledConsumesRecord(t *testing.T) {
	k, ctx, bank := setupBurnKeeperWithLiability(t, math.ZeroInt())
	p := types.DefaultParams()
	p.Enabled = false
	if err := k.SetParams(ctx, p); err != nil {
		t.Fatal(err)
	}
	bank.set(authtypes.NewModuleAddress(authtypes.FeeCollectorName), math.NewInt(1_000))
	if err := k.RecordAMMProtocolFee(ctx, math.NewInt(1_000)); err != nil {
		t.Fatal(err)
	}
	if err := k.DistributeFees(ctx); err != nil {
		t.Fatal(err)
	}
	if !k.GetAMMPendingProtocolFee(ctx).IsZero() {
		t.Fatal("record survived a disabled split")
	}
}

// An export never carries an unconsumed record.
func TestExportRefusesPendingAMMRecord(t *testing.T) {
	k, ctx, _ := setupBurnKeeperWithLiability(t, math.ZeroInt())
	if err := k.RecordAMMProtocolFee(ctx, math.NewInt(5)); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("export with a pending AMM record did not panic")
		}
	}()
	k.ExportGenesis(ctx)
}
