package keeper

import (
	"testing"

	"cosmossdk.io/math"

	"github.com/qorechain/qorechain-core/x/burn/types"
)

// TestSetParamsRefusesUnboundedShare checks a share outside
// [0, 1] whose sum still comes to 1.0 is refused and nothing is written.
func TestSetParamsRefusesUnboundedShare(t *testing.T) {
	k, ctx, _ := setupBurnKeeperWithLiability(t, math.ZeroInt())
	before := k.GetParams(ctx)

	bad := types.DefaultParams()
	bad.ValidatorShare = math.LegacyMustNewDecFromStr("1.30")
	bad.TreasuryShare = math.LegacyMustNewDecFromStr("-0.73")
	if err := k.SetParams(ctx, bad); err == nil {
		t.Fatal("SetParams accepted a negative treasury share")
	}
	after := k.GetParams(ctx)
	if !after.ValidatorShare.Equal(before.ValidatorShare) || !after.TreasuryShare.Equal(before.TreasuryShare) {
		t.Fatalf("refused params were written: %+v", after)
	}
}
