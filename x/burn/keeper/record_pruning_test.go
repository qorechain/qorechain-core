package keeper

import (
	"testing"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"

	"github.com/qorechain/qorechain-core/x/burn/types"
)

// Per-burn records older than the retention window are pruned,
// a bounded number per burn.

func setRecordPruning(t *testing.T, on bool) {
	t.Helper()
	prev := RecordPruningEnabled
	RecordPruningEnabled = func(sdk.Context) bool { return on }
	t.Cleanup(func() { RecordPruningEnabled = prev })
}

func countBurnRecords(k Keeper, ctx sdk.Context) int {
	return len(k.GetBurnRecords(ctx, 1_000_000))
}

// seedOldRecords writes n records at heights 1..n, far behind the window.
func seedOldRecords(t *testing.T, k Keeper, ctx sdk.Context, n int) {
	t.Helper()
	for i := 1; i <= n; i++ {
		r := types.BurnRecord{Source: types.BurnSourceGasFee, Amount: math.NewInt(1), Height: int64(i)}
		if err := k.addBurnRecord(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
}

func burnOnce(t *testing.T, k Keeper, ctx sdk.Context, bank *bankStub) {
	t.Helper()
	bank.set(authtypes.NewModuleAddress(types.ModuleName), math.NewInt(10))
	if err := k.BurnFromSource(ctx, types.BurnSourceGasFee, math.NewInt(1), ""); err != nil {
		t.Fatal(err)
	}
}

func TestBurnRecordPruningOff(t *testing.T) {
	setRecordPruning(t, false)
	k, ctx, bank := setupBurnKeeperWithLiability(t, math.ZeroInt())
	ctx = ctx.WithBlockHeight(BurnRecordRetentionBlocks + 100)
	seedOldRecords(t, k, ctx, 40)
	burnOnce(t, k, ctx, bank)
	if got := countBurnRecords(k, ctx); got != 41 {
		t.Fatalf("below the switch every record is kept: %d, want 41", got)
	}
}

func TestBurnRecordPruningOn(t *testing.T) {
	setRecordPruning(t, true)
	k, ctx, bank := setupBurnKeeperWithLiability(t, math.ZeroInt())
	ctx = ctx.WithBlockHeight(BurnRecordRetentionBlocks + 100)
	seedOldRecords(t, k, ctx, 40)
	// A record inside the window is never pruned.
	recent := types.BurnRecord{Source: types.BurnSourceGasFee, Amount: math.NewInt(1), Height: ctx.BlockHeight() - 10}
	if err := k.addBurnRecord(ctx, recent); err != nil {
		t.Fatal(err)
	}

	burnOnce(t, k, ctx, bank)
	// 40 old + 1 recent + 1 new, minus one bounded batch.
	if got, want := countBurnRecords(k, ctx), 42-MaxBurnRecordPrunesPerBurn; got != want {
		t.Fatalf("after one burn %d records, want %d", got, want)
	}
	// Later blocks: each burn writes its own record (the key carries the height).
	burnOnce(t, k, ctx.WithBlockHeight(ctx.BlockHeight()+1), bank)
	burnOnce(t, k, ctx.WithBlockHeight(ctx.BlockHeight()+2), bank)
	// The backlog is gone; the recent record and the three new ones remain.
	if got := countBurnRecords(k, ctx); got != 4 {
		t.Fatalf("after draining %d records, want 4", got)
	}
	for _, r := range k.GetBurnRecords(ctx, 100) {
		if r.Height < ctx.BlockHeight()-BurnRecordRetentionBlocks {
			t.Fatalf("record at height %d survived outside the window", r.Height)
		}
	}
}
