package keeper

import (
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/lightnode/types"
)

// The reward pool query says whether the monthly bound is in force and when
// the pool last settled.
func TestQueryRewardPoolCapAndTime(t *testing.T) {
	k, ctx, _ := setupLightnodeKeeperWithBank(t)
	pool := k.GetRewardPool(ctx)
	pool.LastDistributionHeight = 41
	pool.LastDistributionTime = 1_800_000_123
	if err := k.SetRewardPool(ctx, pool); err != nil {
		t.Fatal(err)
	}
	prev := MonthlyCapEnabled
	t.Cleanup(func() { MonthlyCapEnabled = prev })
	for _, on := range []bool{false, true} {
		MonthlyCapEnabled = func(sdk.Context) bool { return on }
		res, err := NewQueryServer(k).RewardPool(ctx, &types.QueryRewardPoolRequest{})
		if err != nil {
			t.Fatal(err)
		}
		if res.MonthlyCapActive != on || res.LastDistributionTime != 1_800_000_123 || res.LastDistributionHeight != 41 {
			t.Fatalf("cap=%v: %+v", on, res)
		}
	}
}
