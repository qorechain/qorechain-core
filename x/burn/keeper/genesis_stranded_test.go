package keeper

import (
	"testing"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/burn/types"
)

// Export then import keeps the stranded share record, so a
// chain relaunched from an export can still release it by vote. A chain that
// never took the snapshot exports no record and imports none.
func TestGenesisRoundTripKeepsStrandedRewards(t *testing.T) {
	k, ctx, bank := setupBurnKeeperWithLiability(t, math.NewInt(400))

	if gs := k.ExportGenesis(ctx); gs.StrandedRewards != nil {
		t.Fatalf("exported a record before the snapshot: %+v", gs.StrandedRewards)
	}

	bank.set(k.distributionModuleAddress(), math.NewInt(1_000))
	k.EnsureStrandedSnapshot(ctx)
	want := k.GetStrandedRewards(ctx)

	gs := k.ExportGenesis(ctx)
	if gs.StrandedRewards == nil {
		t.Fatal("export dropped the stranded record")
	}
	if err := gs.Validate(); err != nil {
		t.Fatal(err)
	}

	k2, ctx2, _ := setupBurnKeeperWithLiability(t, math.NewInt(400))
	k2.InitGenesis(ctx2, *gs)
	got := k2.GetStrandedRewards(ctx2)
	if !got.Initialized || !got.Reserved.Equal(want.Reserved) || !got.Released.Equal(want.Released) ||
		got.SnapshotHeight != want.SnapshotHeight {
		t.Fatalf("imported %+v, want %+v", got, want)
	}

	// And the record is usable after the import.
	k3, ctx3, bank3 := setupBurnKeeperWithLiability(t, math.NewInt(400))
	k3.InitGenesis(ctx3, *gs)
	bank3.set(k3.distributionModuleAddress(), math.NewInt(1_000))
	dest := sdk.AccAddress([]byte("a-destination-acct00")).String()
	if err := k3.ReleaseStranded(ctx3, want.Reserved.AddRaw(1), dest); err == nil {
		t.Fatal("released more than the imported reserve")
	}
	if err := k3.ReleaseStranded(ctx3, want.Reserved, dest); err != nil {
		t.Fatalf("release after import: %v", err)
	}

	// A genesis without the record (older files) imports no record.
	k4, ctx4, _ := setupBurnKeeperWithLiability(t, math.NewInt(0))
	plain := *types.DefaultGenesisState()
	k4.InitGenesis(ctx4, plain)
	if k4.GetStrandedRewards(ctx4).Initialized {
		t.Fatal("a genesis without the field produced a record")
	}
}
