package keeper

import (
	"testing"
	"time"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/lightnode/types"
)

// The monthly bound is a rate: max_reward_per_month_per_node prorated over the
// seconds since the previous settlement. From lightnode-monthly-elapsed-clamp
// those seconds are clamped to one reward month, so a settlement after a gap
// longer than 30 days credits a node at most a month's maximum. Below the
// switch a 45-day gap prorates to 1.5 months, as history did.
func TestMonthlyBoundElapsedClampedToOneMonth(t *testing.T) {
	prevCap, prevClamp, prevWin := MonthlyCapEnabled, MonthlyElapsedClampEnabled, RegistrationWindowEnabled
	defer func() {
		MonthlyCapEnabled, MonthlyElapsedClampEnabled, RegistrationWindowEnabled = prevCap, prevClamp, prevWin
	}()
	MonthlyCapEnabled = func(sdk.Context) bool { return true }
	RegistrationWindowEnabled = nil

	k, ctx := setupLightnodeKeeper(t)
	params := types.DefaultParams()
	t0 := time.Unix(1_767_225_600, 0).UTC()
	pool := types.RewardPool{LastDistributionTime: t0.Unix(), LastDistributionHeight: 1000}
	node := types.LightNodeInfo{RegisteredAt: 1, RegisteredAtTime: t0.Unix() - 1000}
	full := sdkmath.LegacyOneDec()
	half := sdkmath.LegacyMustNewDecFromStr("0.5")

	for _, c := range []struct {
		name   string
		clamp  bool
		gap    time.Duration
		uptime sdkmath.LegacyDec
		want   int64 // uqor
	}{
		// Below the switch: no ceiling on the elapsed time.
		{"off, 10 days", false, 10 * 24 * time.Hour, full, 666_666_666},
		{"off, 30 days", false, 30 * 24 * time.Hour, full, 2_000_000_000},
		{"off, 45 days", false, 45 * 24 * time.Hour, full, 3_000_000_000},
		{"off, 400 days", false, 400 * 24 * time.Hour, full, 26_666_666_666},
		// From the switch: the same up to a month, a month's maximum beyond.
		{"on, 10 days", true, 10 * 24 * time.Hour, full, 666_666_666},
		{"on, 30 days", true, 30 * 24 * time.Hour, full, 2_000_000_000},
		{"on, 45 days", true, 45 * 24 * time.Hour, full, 2_000_000_000},
		{"on, 400 days", true, 400 * 24 * time.Hour, full, 2_000_000_000},
		{"on, 45 days, half uptime", true, 45 * 24 * time.Hour, half, 1_000_000_000},
	} {
		on := c.clamp
		MonthlyElapsedClampEnabled = func(sdk.Context) bool { return on }
		at := ctx.WithBlockHeight(2000).WithBlockTime(t0.Add(c.gap))
		got := k.nodeBound(at, params, pool, node, 1000, c.uptime)
		if !got.Equal(sdkmath.NewInt(c.want)) {
			t.Errorf("%s: bound %s uqor, want %d", c.name, got, c.want)
		}
	}
}
