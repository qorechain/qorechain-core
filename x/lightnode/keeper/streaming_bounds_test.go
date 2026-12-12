package keeper

import (
	"math"
	"testing"
	"time"

	sdkmath "cosmossdk.io/math"

	"github.com/qorechain/qorechain-core/x/lightnode/types"
)

// Regression tests for lightnode-reward-streaming.

// P1: a suspended licence stops pay, and resuming it brings no back pay; the
// per-settlement step stays within its cap.
func TestStreamingResumeNoBackPay(t *testing.T) {
	gates(t, true, true)
	c := newChain(t, nil)
	lic := toggleLicence{off: map[string]bool{}}
	c.k.licenseKeeper = lic
	a, b := operatorAddr(1), operatorAddr(2)
	c.h = 50
	c.register(a)
	c.register(b)
	c.run(10_000)
	lic.off[a] = true
	pa, pb := c.paidOf(a), c.paidOf(b)
	c.run(100_000)
	if !c.paidOf(a).Equal(pa) {
		t.Fatalf("suspended node paid %s", c.paidOf(a).Sub(pa))
	}
	t.Logf("during suspension B got %s (cap over 90k blocks %s)", c.paidOf(b).Sub(pb), capFor(90_000))
	lic.off[a] = false
	c.maxStep[a] = sdkmath.ZeroInt()
	pa = c.paidOf(a)
	c.run(100_100)
	got := c.paidOf(a).Sub(pa)
	if got.GT(stepCap()) {
		t.Fatalf("back pay: %s > stepCap %s", got, stepCap())
	}
	if !got.IsPositive() {
		t.Fatalf("no pay after resume")
	}
	c.run(120_000)
	if c.maxStep[a].GT(stepCap()) {
		t.Fatalf("maxStep %s > stepCap", c.maxStep[a])
	}
}

// P2: an unlicensed node leaves the eligible set and the total weight, so its
// share is re-offered to the others.
func TestStreamingEligibleTotalExcludesUnlicensed(t *testing.T) {
	gates(t, true, true)
	c := newChain(t, nil)
	lic := toggleLicence{off: map[string]bool{}}
	c.k.licenseKeeper = lic
	a, b := operatorAddr(1), operatorAddr(2)
	c.h = 50
	c.register(a)
	c.register(b)
	c.run(2_000)
	lic.off[a] = true
	el, tot := c.k.eligibleNodes(c.at(2_000), c.k.GetParams(c.ctx))
	if len(el) != 1 || el[0].info.Address != b || !tot.Equal(el[0].weight) {
		t.Fatal("unlicensed node still weighted")
	}
	pool := c.k.GetRewardPool(c.ctx)
	small := sdkmath.NewInt(1000)
	sh := c.k.waterFill(c.at(2_100), c.k.GetParams(c.ctx), pool, el, 100, small)
	if !sh[0].Equal(small) {
		t.Fatalf("B got %s of %s", sh[0], small)
	}
}

// P3: retroSpan edge inputs never panic, and a credited span ends at or before
// the plan block and after its start.
func TestStreamingRetroSpanEdges(t *testing.T) {
	gates(t, true, true)
	k, ctx, _ := setupStreamingKeeper(t, nil)
	anchor := capLiveAnchors["qorechain-vladi"]
	plan := int64(4_300_000)
	planTime := anchor.time + (plan-anchor.height)*478/100
	at := ctx.WithChainID("qorechain-vladi").WithBlockHeight(plan).WithBlockTime(time.Unix(planTime, 0))
	params := k.GetParams(at)
	an := anchorFor(at, anchor.height)
	cases := []types.LightNodeInfo{
		{RegisteredAt: plan, RegisteredAtTime: planTime},
		{RegisteredAt: plan + 5, RegisteredAtTime: planTime + 5},
		{RegisteredAt: 0, RegisteredAtTime: anchor.time - 100},
		{RegisteredAt: 0, RegisteredAtTime: 0},
		{RegisteredAt: 1, RegisteredAtTime: 1},
		{RegisteredAt: plan - 1, RegisteredAtTime: planTime},
		{RegisteredAt: plan - 2000, RegisteredAtTime: planTime + 1000}, // time after plan (impossible, defensive)
		{RegisteredAt: anchor.height, RegisteredAtTime: anchor.time, LastHeartbeat: anchor.height},
		{RegisteredAt: 4_000_000, RegisteredAtTime: 0, LastHeartbeat: 4_100_000},
		{RegisteredAt: 3_000_000, RegisteredAtTime: 0, LastHeartbeat: 3_000_100},
	}
	for i, n := range cases {
		for _, a := range []*capLiveAnchor{an, nil} {
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Errorf("case %d anchor=%v panic: %v", i, a != nil, r)
					}
				}()
				s, e, _, _, why := retroSpan(at, params, n, a)
				if why == "" && (e > planTime || e <= s) {
					t.Errorf("case %d: start %d end %d plan %d", i, s, e, planTime)
				}
			}()
		}
	}
}

// P4: heartbeat params near MaxInt64 (Validate bounds them
// only below) made last + interval + grace wrap negative, and timeAt then
// panicked with "Int64() out of bound" inside the upgrade handler. The node is
// now skipped with a reason, and the migration completes.
func TestStreamingRetroSpanHugeParams(t *testing.T) {
	gates(t, true, true)
	k, ctx, bank := setupStreamingKeeper(t, nil)
	anchor := capLiveAnchors["qorechain-vladi"]
	plan := int64(4_300_000)
	planTime := anchor.time + (plan-anchor.height)*478/100
	at := ctx.WithChainID("qorechain-vladi").WithBlockHeight(plan).WithBlockTime(time.Unix(planTime, 0))
	params := k.GetParams(at)
	params.HeartbeatInterval = math.MaxInt64 - 10
	params.HeartbeatGracePeriod = 100
	if err := params.Validate(); err != nil {
		t.Fatalf("the params must be valid for the case to matter: %v", err)
	}
	nodes := []types.LightNodeInfo{
		{Address: operatorAddr(1), Status: types.NodeStatusActive, RegisteredAt: 4_200_000, RegisteredAtTime: planTime - 400_000, LastHeartbeat: 4_250_000},
		{Address: operatorAddr(2), Status: types.NodeStatusActive, RegisteredAt: 4_200_000, RegisteredAtTime: 0, LastHeartbeat: 4_250_000},
	}
	for _, n := range nodes {
		for _, a := range []*capLiveAnchor{anchorFor(at, anchor.height), nil} {
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("regTime=%d anchor=%v: panic %v", n.RegisteredAtTime, a != nil, r)
					}
				}()
				s, e, _, _, why := retroSpan(at, params, n, a)
				want := "heartbeat deadline out of range"
				if n.RegisteredAtTime == 0 && a == nil {
					want = "registration time unknown" // the start is checked first
				}
				if why != want || s != 0 || e != 0 {
					t.Fatalf("regTime=%d anchor=%v: start %d end %d why %q", n.RegisteredAtTime, a != nil, s, e, why)
				}
			}()
		}
	}

	// A huge interval that does not overflow is a real height past the plan:
	// the node was active at the plan and its span runs to the plan block.
	big := params
	big.HeartbeatInterval = math.MaxInt64 / 2
	s, e, _, endEst, why := retroSpan(at, big, nodes[0], anchorFor(at, anchor.height))
	if why != "" || e != planTime || endEst || s != nodes[0].RegisteredAtTime {
		t.Fatalf("non-overflowing huge interval: start %d end %d est %v why %q", s, e, endEst, why)
	}

	// The whole migration, run with the huge params in state, completes and
	// records the skip instead of panicking.
	if err := k.SetParams(at, params); err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes {
		setNode(t, k, at, n)
	}
	reserved := sdkmath.NewInt(1_000_000_000)
	bank.set(moduleAddrOf(types.ModuleName), reserved)
	if err := k.SetRewardPool(at, types.RewardPool{Reserved: reserved, Payable: sdkmath.ZeroInt(), Outstanding: sdkmath.ZeroInt(),
		Initialized: true, LastDistributionHeight: plan - 100, LastDistributionTime: planTime - 478}); err != nil {
		t.Fatal(err)
	}
	res, err := k.MigrateRewardStreaming(at, nil, anchor.height)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Ran || !res.Credited.IsZero() {
		t.Fatalf("migration ran=%v credited %s", res.Ran, res.Credited)
	}
	for _, n := range nodes {
		if res.Skipped[n.Address] != "heartbeat deadline out of range" {
			t.Fatalf("node %s skip reason %q", n.Address, res.Skipped[n.Address])
		}
	}
}

// heartbeatDeadline and timeAt at the int64 edges.
func TestStreamingDeadlineAndTimeAtEdges(t *testing.T) {
	for _, c := range []struct {
		last, iv, grace, want int64
		ok                    bool
	}{
		{100, 1000, 100, 1200, true},
		{0, 1, 0, 1, true},
		{math.MaxInt64 - 2, 1, 1, math.MaxInt64, true},
		{math.MaxInt64 - 2, 1, 2, 0, false},
		{4_250_000, math.MaxInt64 - 10, 100, 0, false},
		{1, math.MaxInt64, 0, 0, false},
		{-1, 1, 1, 0, false},
		{1, 1, -1, 0, false},
	} {
		got, ok := heartbeatDeadline(c.last, c.iv, c.grace)
		if ok != c.ok || (ok && got != c.want) {
			t.Fatalf("heartbeatDeadline(%d,%d,%d) = %d,%v want %d,%v", c.last, c.iv, c.grace, got, ok, c.want, c.ok)
		}
	}
	_, ctx, _ := setupStreamingKeeper(t, nil)
	at := ctx.WithBlockHeight(4_300_000).WithBlockTime(time.Unix(1_795_100_000, 0))
	for _, h := range []int64{math.MinInt64, math.MaxInt64} {
		if _, ok := timeAt(at, h, 1, 1); ok {
			t.Fatalf("timeAt(%d) placed a height beyond int64 seconds", h)
		}
	}
	if got, ok := timeAt(at, 4_300_000, 1, 1); !ok || got != 1_795_100_000 {
		t.Fatalf("timeAt(plan) = %d,%v", got, ok)
	}
}
