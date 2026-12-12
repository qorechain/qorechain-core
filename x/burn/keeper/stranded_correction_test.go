package keeper

import (
	"testing"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// The v3.2.0 snapshot subtracted the unwithdrawn commission
// twice. The mainnet figures at height 2,981,741: balance 47,668,405,438,613,
// outstanding (commission included) 37,167,862,731,754, accumulated
// commission 3,807,496,785,529.
var (
	mnBalance     = math.NewInt(47_668_405_438_613)
	mnOutstanding = math.NewInt(37_167_862_731_754)
	mnCommission  = math.NewInt(3_807_496_785_529)
)

func mainnetLiability() liabilityStub {
	claims := mnOutstanding
	return liabilityStub{owed: mnOutstanding.Add(mnCommission), claims: &claims}
}

// The v3.2.0 snapshot is unchanged (it still uses TotalOwed, so the v3.2.0
// handler replays), and the v3.2.3 correction raises the reserve by exactly
// the commission that was counted twice.
func TestStrandedCorrectionRaisesReserveByTheDoubleCountedCommission(t *testing.T) {
	k, ctx, bank := setupBurnKeeperWithLiability(t, math.ZeroInt())
	k.distrKeeper = mainnetLiability()
	bank.set(k.distributionModuleAddress(), mnBalance)

	snap := k.EnsureStrandedSnapshot(ctx)
	if want := math.NewInt(6_693_045_921_330); !snap.Reserved.Equal(want) {
		t.Fatalf("v3.2.0 snapshot %s, want the recorded mainnet value %s", snap.Reserved, want)
	}

	before, after, changed, err := k.CorrectStrandedReserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !changed || !before.Reserved.Equal(snap.Reserved) {
		t.Fatalf("changed=%v before=%s", changed, before.Reserved)
	}
	if got := after.Reserved.Sub(before.Reserved); !got.Equal(mnCommission) {
		t.Fatalf("reserve raised by %s, want %s", got, mnCommission)
	}
	stored := k.GetStrandedRewards(ctx)
	if !stored.Reserved.Equal(mnBalance.Sub(mnOutstanding)) || !stored.Released.IsZero() ||
		!stored.Initialized || stored.SnapshotHeight != snap.SnapshotHeight {
		t.Fatalf("stored record %+v", stored)
	}

	// Running it again changes nothing.
	if _, _, changed, err := k.CorrectStrandedReserve(ctx); err != nil || changed {
		t.Fatalf("second run changed=%v err=%v", changed, err)
	}
}

// Coins already released have left the balance, so the correction lands on
// the amount still releasable and keeps Released as it was.
func TestStrandedCorrectionAfterARelease(t *testing.T) {
	k, ctx, bank := setupBurnKeeperWithLiability(t, math.ZeroInt())
	claims := math.NewInt(600)
	k.distrKeeper = liabilityStub{owed: math.NewInt(700), claims: &claims}
	bank.set(k.distributionModuleAddress(), math.NewInt(1_000))
	k.EnsureStrandedSnapshot(ctx) // reserved 300 (1000 - 700)

	dest := sdk.AccAddress([]byte("a-destination-acct00")).String()
	if err := k.ReleaseStranded(ctx, math.NewInt(100), dest); err != nil {
		t.Fatal(err)
	}
	// balance 900, claims 600: 300 still releasable, 100 released.
	_, after, changed, err := k.CorrectStrandedReserve(ctx)
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if !after.Reserved.Equal(math.NewInt(300)) || !after.Released.Equal(math.NewInt(100)) {
		t.Fatalf("reserved %s released %s, want 300 and 100", after.Reserved, after.Released)
	}
}

// The correction never lowers the reserve, and leaves an uninitialized record
// alone.
func TestStrandedCorrectionNeverLowersAndNeedsASnapshot(t *testing.T) {
	k, ctx, bank := setupBurnKeeperWithLiability(t, math.NewInt(400))
	bank.set(k.distributionModuleAddress(), math.NewInt(1_000))

	if _, after, changed, err := k.CorrectStrandedReserve(ctx); err != nil || changed || after.Initialized {
		t.Fatalf("uninitialized: changed=%v initialized=%v err=%v", changed, after.Initialized, err)
	}

	k.EnsureStrandedSnapshot(ctx) // reserved 600
	more := math.NewInt(900)
	k.distrKeeper = liabilityStub{owed: math.NewInt(400), claims: &more}
	_, after, changed, err := k.CorrectStrandedReserve(ctx)
	if err != nil || changed || !after.Reserved.Equal(math.NewInt(600)) {
		t.Fatalf("lowered: changed=%v reserved=%s err=%v", changed, after.Reserved, err)
	}
}
