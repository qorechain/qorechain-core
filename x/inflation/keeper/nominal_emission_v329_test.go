package keeper

import (
	"testing"

	"cosmossdk.io/math"

	"github.com/qorechain/qorechain-core/x/inflation/types"
)

// NominalEpochEmission is what the next epoch of nominal length mints, by the
// mint's own formula, and writes nothing: fixed mode the fixed amount, target
// mode the bonded stake's need over the nominal epoch, zero while disabled.
func TestNominalEpochEmission(t *testing.T) {
	bank := newMintBank(4_000_000_000_000_000)
	k, ctx := setupEmission(t, bank)
	bonded := int64(1_000_000_000_000_000)
	v324Switches(t, true, false, bonded, nil)

	if err := k.SetParams(ctx, epochParams(types.EmissionModeFixed)); err != nil {
		t.Fatal(err)
	}
	p, e := storeBytes(ctx, k)
	if got := k.NominalEpochEmission(ctx); !got.Equal(math.NewInt(16_239_000_000)) {
		t.Fatalf("fixed: %s", got)
	}
	if p2, e2 := storeBytes(ctx, k); p2 != p || e2 != e {
		t.Fatal("NominalEpochEmission wrote to the store")
	}
	// It is what the epoch then mints.
	ctx = runAtEpoch(t, k, ctx, ctx.BlockTime())
	if got := bank.bal("fee_collector"); !got.Equal(math.NewInt(16_239_000_000)) {
		t.Fatalf("fixed epoch minted %s", got)
	}

	if err := k.SetParams(ctx, epochParams(types.EmissionModeTargetAPY)); err != nil {
		t.Fatal(err)
	}
	want := types.TargetAPYEmission(math.NewInt(bonded), 1667, math.LegacyMustNewDecFromStr("0.47"), 86_400)
	if got := k.NominalEpochEmission(ctx); !got.Equal(want) {
		t.Fatalf("target_apy: %s, want %s", got, want)
	}

	off := epochParams(types.EmissionModeFixed)
	off.Enabled = false
	if err := k.SetParams(ctx, off); err != nil {
		t.Fatal(err)
	}
	if got := k.NominalEpochEmission(ctx); !got.IsZero() {
		t.Fatalf("disabled: %s", got)
	}
}
