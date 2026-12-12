package keeper

import (
	"testing"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/burn/types"
)

// A recorded reserve above the distribution module's live
// surplus (the reporter's devnet: reserve 2,000,000,000, outstanding rewards
// 900,000,000, balance 1,800,000,000, so a surplus of 900,000,000) let a passed
// proposal release 1,500,000,000 and leave the rewards 599,999,999 short.
// From burn-release-live-surplus-bound the release is refused; below it the
// v3.2.8 behaviour replays.
func TestReleaseBoundedByLiveSurplus(t *testing.T) {
	defer func(g func(sdk.Context) bool) { ReleaseLiveSurplusBoundEnabled = g }(ReleaseLiveSurplusBoundEnabled)
	dest := sdk.AccAddress([]byte("a-destination-acct00")).String()

	setup := func() (Keeper, sdk.Context, *bankStub) {
		k, ctx, bank := setupBurnKeeperWithLiability(t, math.NewInt(900_000_000))
		bank.set(k.distributionModuleAddress(), math.NewInt(1_800_000_000))
		if err := k.SetStrandedRewards(ctx, types.StrandedRewards{
			Reserved: math.NewInt(2_000_000_000), Released: math.ZeroInt(), Initialized: true, SnapshotHeight: 1,
		}); err != nil {
			t.Fatal(err)
		}
		return k, ctx, bank
	}

	// Switch on: over the live surplus refused, nothing moves; up to it allowed.
	ReleaseLiveSurplusBoundEnabled = func(sdk.Context) bool { return true }
	k, ctx, bank := setup()
	if err := k.ReleaseStranded(ctx, math.NewInt(1_500_000_000), dest); err == nil {
		t.Fatal("released 1,500,000,000 with a live surplus of 900,000,000")
	}
	if got := bank.get(dest); !got.IsZero() {
		t.Fatalf("destination received %s after a refusal", got)
	}
	if err := k.ReleaseStranded(ctx, math.NewInt(900_000_001), dest); err == nil {
		t.Fatal("released one uqor above the live surplus")
	}
	if err := k.ReleaseStranded(ctx, math.NewInt(900_000_000), dest); err != nil {
		t.Fatalf("release of exactly the live surplus refused: %v", err)
	}
	if rem := bank.get(k.distributionModuleAddress().String()); !rem.Equal(math.NewInt(900_000_000)) {
		t.Fatalf("distribution holds %s, want the 900,000,000 it owes", rem)
	}
	if err := k.ReleaseStranded(ctx, math.NewInt(1), dest); err == nil {
		t.Fatal("released from a module with no surplus left")
	}
	rec := k.GetStrandedRewards(ctx)
	if !rec.Reserved.Equal(math.NewInt(1_100_000_000)) || !rec.Released.Equal(math.NewInt(900_000_000)) {
		t.Fatalf("record reserved %s released %s", rec.Reserved, rec.Released)
	}

	// Nil gate (harness without wiring) is ON.
	ReleaseLiveSurplusBoundEnabled = nil
	k, ctx, _ = setup()
	if err := k.ReleaseStranded(ctx, math.NewInt(1_500_000_000), dest); err == nil {
		t.Fatal("nil gate: over-release accepted")
	}

	// Switch off: the v3.2.8 behaviour (only the record bounds it).
	ReleaseLiveSurplusBoundEnabled = func(sdk.Context) bool { return false }
	k, ctx, bank = setup()
	if err := k.ReleaseStranded(ctx, math.NewInt(1_500_000_000), dest); err != nil {
		t.Fatalf("below the switch the v3.2.8 release must replay: %v", err)
	}
	if rem := bank.get(k.distributionModuleAddress().String()); !rem.Equal(math.NewInt(300_000_000)) {
		t.Fatalf("below the switch distribution holds %s, want 300,000,000 (v3.2.8 over-release)", rem)
	}
}
