package keeper

import (
	"errors"
	"testing"

	"cosmossdk.io/math"

	"github.com/qorechain/qorechain-core/x/inflation/types"
)

// A negative max_total_emission is refused as sent, with
// no cap stored and with the cap guard off, where it used to pass as "no cap".
func TestNegativeEmissionCapRefusedByTheHandler(t *testing.T) {
	withCapGuard(t, false)
	k, ctx := setupInflationKeeper(t)
	if err := update(k, ctx, math.NewInt(-1)); !errors.Is(err, types.ErrInvalidParams) {
		t.Fatalf("negative cap: %v", err)
	}
	if p := k.GetParams(ctx); p.MaxTotalEmission != nil {
		t.Fatalf("a cap was stored: %v", p.MaxTotalEmission)
	}

	msg := &types.MsgUpdateParams{
		Authority:          k.Authority(),
		Schedule:           []types.Tier{{Year: 1, InflationRate: math.LegacyNewDecWithPrec(2, 2)}},
		EpochLength:        43_200,
		Enabled:            true,
		FixedEpochEmission: math.NewInt(-5),
	}
	if _, err := NewMsgServerImpl(k).UpdateParams(ctx, msg); !errors.Is(err, types.ErrInvalidParams) {
		t.Fatalf("negative fixed emission: %v", err)
	}

	// Zero and an unset amount still mean "no cap"; a positive one is stored.
	if err := update(k, ctx, math.ZeroInt()); err != nil {
		t.Fatalf("zero cap: %v", err)
	}
	if err := update(k, ctx, math.Int{}); err != nil {
		t.Fatalf("unset cap: %v", err)
	}
	if err := update(k, ctx, mainnetCap); err != nil || !k.GetParams(ctx).EmissionCap().Equal(mainnetCap) {
		t.Fatalf("positive cap: %v", err)
	}
}
