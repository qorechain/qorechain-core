package keeper

import (
	storetypes "cosmossdk.io/store/types"
	"testing"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// Nothing is enabled until somebody enables it: that absence is what keeps a
// node replaying pre-upgrade history on the historical code path.
func TestProtocolFeaturesAreOffUntilEnabled(t *testing.T) {
	ctx, k := setupKeeper(t)
	for _, f := range types.AllProtocolFeatures {
		if k.ProtocolFeatureEnabled(ctx, f) {
			t.Fatalf("%s is enabled on a fresh store", f)
		}
	}
	if err := k.EnableProtocolFeature(ctx, types.FeatureEVMLockedBalanceScaling); err != nil {
		t.Fatal(err)
	}
	if !k.ProtocolFeatureEnabled(ctx, types.FeatureEVMLockedBalanceScaling) {
		t.Fatal("enabling did not enable")
	}
	if k.ProtocolFeatureEnabled(ctx, types.FeatureRedelegationSlashCap) {
		t.Fatal("enabling one feature enabled another")
	}
	if err := k.EnableProtocolFeature(ctx, types.FeatureEVMLockedBalanceScaling); err != nil {
		t.Fatalf("enabling twice must be a no-op, got %v", err)
	}
	if err := k.EnableProtocolFeature(ctx, ""); err == nil {
		t.Fatal("an empty feature name was accepted")
	}
}

// InitGenesis writes exactly the features the genesis lists: none for the
// genuine genesis of an upgrading network (no store key at height 0), the
// released set for a chain born on this binary; and an export gives the list
// back so a re-genesis carries the switches over.
func TestProtocolFeaturesFollowTheGenesisList(t *testing.T) {
	ctx, k := setupKeeper(t)

	upgradeCase := *types.DefaultGenesisState()
	upgradeCase.ProtocolFeatures = nil
	k.InitGenesis(ctx, upgradeCase)
	for _, f := range types.AllProtocolFeatures {
		if k.ProtocolFeatureEnabled(ctx, f) {
			t.Fatalf("%q enabled at height 0 by a genesis that lists no feature", f)
		}
	}
	if got := k.EnabledProtocolFeatures(ctx); got != nil {
		t.Fatalf("export lists %v after a featureless genesis", got)
	}

	ctx2, k2 := setupKeeper(t)
	k2.InitGenesis(ctx2, *types.DefaultGenesisState())
	for _, f := range types.AllProtocolFeatures {
		if !k2.ProtocolFeatureEnabled(ctx2, f) {
			t.Fatalf("released feature %q not enabled by the default genesis", f)
		}
	}
	if !k2.ProtocolFeatureEnabled(ctx2, types.FeatureEVMPQCAuthorisationWindow) {
		t.Fatal("the EVM-lane window must be enabled at genesis: it is released in v3.2.0")
	}
	if got := k2.ExportGenesis(ctx2).ProtocolFeatures; len(got) != len(types.AllProtocolFeatures) {
		t.Fatalf("export lists %v, want %v", got, types.AllProtocolFeatures)
	}
}

// The read costs nothing under a metered context: the record is consulted
// inside transaction execution, and a charged read made gas differ between
// a node on this binary and one on the previous (measured: +1,000).
func TestProtocolFeatureReadIsFreeUnderTheGasMeter(t *testing.T) {
	ctx, k := setupKeeper(t)
	metered := ctx.WithGasMeter(storetypes.NewGasMeter(1_000_000))
	before := metered.GasMeter().GasConsumed()
	_ = k.ProtocolFeatureEnabled(metered, types.FeatureEVMLockedBalanceScaling)
	if got := metered.GasMeter().GasConsumed() - before; got != 0 {
		t.Fatalf("a feature read consumed %d gas; it must be free", got)
	}
}
