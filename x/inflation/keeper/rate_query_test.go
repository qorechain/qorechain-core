package keeper

import (
	"testing"
	"time"

	"cosmossdk.io/math"

	"github.com/qorechain/qorechain-core/x/inflation/types"
)

// In target_apy mode Rate reports the emission of a full nominal
// epoch whatever time has passed in the current one; the minting path still
// sizes an epoch by its real length when it ends.
func TestRateTargetAPYUsesTheNominalEpoch(t *testing.T) {
	bank := &mintBank{supply: math.NewInt(4_420_000_000_000_000)}
	k, ctx := setupEmission(t, bank)
	v324Switches(t, true, false, 1_000_000_000_000_000, nil)
	p := epochParams(types.EmissionModeTargetAPY)
	if err := k.SetParams(ctx, p); err != nil {
		t.Fatal(err)
	}
	info := k.GetEpochInfo(ctx)
	info.LastEpochTime = ctx.BlockTime().Unix()
	if err := k.setEpochInfo(ctx, info); err != nil {
		t.Fatal(err)
	}
	q := NewQueryServerImpl(k).(queryServer)
	var got []string
	for _, after := range []time.Duration{time.Second, 6 * time.Hour, 23 * time.Hour} {
		res, err := q.Rate(ctx.WithBlockTime(ctx.BlockTime().Add(after)), &types.QueryRateRequest{})
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, res.EpochEmission)
	}
	want := k.targetAPYEmissionFor(ctx, p, info, p.NominalEpochSeconds()).String()
	for i, g := range got {
		if g != want || g == "0" {
			t.Fatalf("query %d: %s, want the nominal-epoch emission %s (all: %v)", i, g, want, got)
		}
	}
}
