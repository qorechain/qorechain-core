package keeper

import (
	"testing"
	"time"

	sdkmath "cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/lightnode/types"
)

// Regression tests of the streaming limits.

// One large-stake node starved every other
// node. Ten nodes, total cap
// per epoch (10 x ~159 QOR) is below the 2,580 QOR inflow, so every node
// should be able to earn its cap. With one 1M QOR stake among nine 1,000 QOR
// stakes the small nodes get ~1/1000 of the stream each and the rest of the
// epoch's inflow is swept to the reserve.
func TestStreamingWhaleStarvesSmallNodes(t *testing.T) {
	for _, whale := range []bool{false, true} {
		gates(t, true, true)
		stakes := stakeMap{}
		for i := 0; i < 10; i++ {
			stakes[operatorAddr(i)] = sdkmath.NewInt(1_000_000_000)
		}
		if whale {
			stakes[operatorAddr(0)] = sdkmath.NewInt(1_000_000_000_000)
		}
		c := newChain(t, stakes)
		c.h = 100
		for i := 0; i < 10; i++ {
			c.register(operatorAddr(i))
		}
		c.run(epochBlocks)
		base := c.paidOf(operatorAddr(5))
		res0 := c.k.GetRewardPool(c.ctx).Reserved
		c.run(3 * epochBlocks)
		got := c.paidOf(operatorAddr(5)).Sub(base)
		capEpochs := capFor(2 * epochBlocks)
		t.Logf("whale=%v: small node paid %s QOR over 2 epochs (cap %s QOR); reserve grew %s QOR",
			whale, qor(got), qor(capEpochs), qor(c.k.GetRewardPool(c.ctx).Reserved.Sub(res0)))
		if got.LT(capEpochs.MulRaw(90).QuoRaw(100)) {
			t.Errorf("whale=%v: small node paid %s QOR, below 90%% of its cap %s QOR while inflow was swept to the reserve",
				whale, qor(got), qor(capEpochs))
		}
	}
}

// Stake is read at the plan block only,
// because state keeps no stake history and nothing stored tells a node that
// was below min_delegated_stake (never paid) from one that claimed. A node
// that bonds just before the plan is credited the whole span. The step
// reports every credited line with the stake it read, which is what the
// per-node table published before the vote is built from; this test
// pins that the line is there, with its stake and full span, so the table
// shows it. (Mainnet at the time of writing: one qualifying node, bonded
// since its registration.)
func TestStreamingRetroCreditStakeReadAtPlanOnly(t *testing.T) {
	gates(t, true, true)
	stakes := stakeMap{}
	addr := operatorAddr(7)
	k, ctx, bank := setupStreamingKeeper(t, stakes)
	anchor := capLiveAnchors["qorechain-vladi"]
	plan := int64(4_300_000)
	planTime := int64(1_795_100_000)
	at := ctx.WithChainID("qorechain-vladi").WithBlockHeight(plan).WithBlockTime(time.Unix(planTime, 0))
	setNode(t, k, at, types.LightNodeInfo{Address: addr, Status: types.NodeStatusActive, RegisteredAt: anchor.height - 10,
		LastHeartbeat: plan - 200, TotalHeartbeats: 600, ExpectedHeartbeats: 600})
	reserved := sdkmath.NewInt(36_605_157_009)
	bank.set(moduleAddrOf(types.ModuleName), reserved)
	if err := k.SetRewardPool(at, types.RewardPool{Reserved: reserved, Payable: sdkmath.ZeroInt(), Outstanding: sdkmath.ZeroInt(),
		Initialized: true, LastDistributionHeight: plan - 50, LastDistributionTime: planTime - 240}); err != nil {
		t.Fatal(err)
	}
	// stake was 0 until the block before the plan (stakeMap default = 10,000 QOR, i.e. bonded now)
	res, err := k.MigrateRewardStreaming(at, nil, anchor.height)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("credited %s QOR to a node bonded at the plan block (stake history is not in state)", qor(res.Credited))
	if len(res.Nodes) != 1 {
		t.Fatalf("lines %+v", res.Nodes)
	}
	line := res.Nodes[0]
	if line.Address != addr || !line.Stake.Equal(sdkmath.NewInt(10_000_000_000)) || line.StartTime != anchor.time ||
		line.EndTime != planTime || !line.Credited.Equal(line.Entitlement) {
		t.Fatalf("the published line must name the node, the stake read at the plan and the full span: %+v", line)
	}
}

// A node active for the whole period that is inactive at the plan
// height (late heartbeat by a few blocks) gets no retro credit at all.
func TestStreamingInactiveAtPlanLosesWholeRetro(t *testing.T) {
	gates(t, true, true)
	k, ctx, bank := setupStreamingKeeper(t, nil)
	anchor := capLiveAnchors["qorechain-vladi"]
	plan := int64(4_300_000)
	planTime := int64(1_795_100_000)
	at := ctx.WithChainID("qorechain-vladi").WithBlockHeight(plan).WithBlockTime(time.Unix(planTime, 0))
	addr := operatorAddr(8)
	setNode(t, k, at, types.LightNodeInfo{Address: addr, Status: types.NodeStatusInactive, RegisteredAt: anchor.height,
		TotalHeartbeats: 637, ExpectedHeartbeats: 637, LastHeartbeat: plan - 1_101})
	reserved := sdkmath.NewInt(36_605_157_009)
	bank.set(moduleAddrOf(types.ModuleName), reserved)
	if err := k.SetRewardPool(at, types.RewardPool{Reserved: reserved, Payable: sdkmath.ZeroInt(), Outstanding: sdkmath.ZeroInt(),
		Initialized: true, LastDistributionHeight: plan - 50, LastDistributionTime: planTime - 240}); err != nil {
		t.Fatal(err)
	}
	res, _ := k.MigrateRewardStreaming(at, nil, anchor.height)
	t.Logf("node with 100%% uptime over %d days, inactive at the plan by 1 block: credited %s, skipped %q",
		(planTime-anchor.time)/86400, qor(res.Credited), res.Skipped[addr])
	if res.Credited.IsZero() {
		t.Fatalf("a node with full uptime over the whole span gets nothing because it is inactive at the plan block")
	}
	// Its span ends where it was marked inactive: last heartbeat + 1,000 +
	// 100 = plan - 1, placed in time from the anchor.
	wantEnd := anchor.time + (plan-1-anchor.height)*(planTime-anchor.time)/(plan-anchor.height)
	if l := res.Nodes[0]; l.EndTime != wantEnd || !l.EndEstimated || l.StartTime != anchor.time {
		t.Fatalf("span %d..%d (end estimated %v), want %d..%d", l.StartTime, l.EndTime, l.EndEstimated, anchor.time, wantEnd)
	}
}

// The migration's done-marker lives under its own key, so
// the pool record keeps its shape and a claim costs the same gas whether the
// marker is set or not.
func TestStreamingClaimGasAfterMigration(t *testing.T) {
	gas := func(migrated bool) uint64 {
		gates(t, true, true)
		k, ctx, bank := setupStreamingKeeper(t, nil)
		addr := operatorAddr(9)
		setNode(t, k, ctx, types.LightNodeInfo{Address: addr, Status: types.NodeStatusActive, RegisteredAt: 1, AccumulatedRewards: "1000"})
		bank.set(moduleAddrOf(types.ModuleName), sdkmath.NewInt(5000))
		if err := k.SetRewardPool(ctx, types.RewardPool{Reserved: sdkmath.NewInt(4000), Payable: sdkmath.ZeroInt(), Outstanding: sdkmath.NewInt(1000),
			Initialized: true, LastDistributionHeight: 1, LastDistributionTime: 5}); err != nil {
			t.Fatal(err)
		}
		if migrated {
			ctx.KVStore(k.storeKey).Set(types.RewardStreamingMigratedKey, []byte{1})
		}
		gctx := ctx.WithGasMeter(storetypes.NewGasMeter(10_000_000))
		if _, err := k.ClaimRewards(gctx, addr); err != nil {
			t.Fatal(err)
		}
		return gctx.GasMeter().GasConsumed()
	}
	a, b := gas(false), gas(true)
	t.Logf("claim gas: pool record without flag %d, with flag %d (delta %d)", a, b, int64(b)-int64(a))
	if a != b {
		t.Errorf("claim gas differs after the migration: %d vs %d", a, b)
	}
}

// I-1, on a real run: a claim after MigrateRewardStreaming costs the same gas
// as the same claim on a chain that holds the same pool record and never ran
// the step (the done-marker is the only other write, under its own key).
func TestStreamingClaimGasSameAfterARealMigration(t *testing.T) {
	gates(t, true, true)
	addr := operatorAddr(9)
	setup := func() (Keeper, sdk.Context) {
		k, ctx, bank := setupStreamingKeeper(t, nil)
		setNode(t, k, ctx, types.LightNodeInfo{Address: addr, Status: types.NodeStatusInactive, RegisteredAt: 1, AccumulatedRewards: "1000",
			TotalHeartbeats: 1, ExpectedHeartbeats: 10})
		bank.set(moduleAddrOf(types.ModuleName), sdkmath.NewInt(5000))
		return k, ctx
	}
	claimGas := func(k Keeper, ctx sdk.Context) uint64 {
		gctx := ctx.WithGasMeter(storetypes.NewGasMeter(10_000_000))
		if _, err := k.ClaimRewards(gctx, addr); err != nil {
			t.Fatal(err)
		}
		return gctx.GasMeter().GasConsumed()
	}
	k1, ctx1 := setup()
	at := ctx1.WithBlockHeight(500).WithBlockTime(time.Unix(1_795_100_000, 0))
	if err := k1.SetRewardPool(at, types.RewardPool{Reserved: sdkmath.NewInt(4000), Payable: sdkmath.ZeroInt(), Outstanding: sdkmath.NewInt(1000),
		Initialized: true, LastDistributionHeight: 400, LastDistributionTime: 1_795_099_000}); err != nil {
		t.Fatal(err)
	}
	if res, err := k1.MigrateRewardStreaming(at, nil, 0); err != nil || !res.Ran || res.Credited.IsPositive() {
		t.Fatalf("migration: %+v %v", res, err)
	}
	after := k1.GetRewardPool(at)
	k2, ctx2 := setup()
	if err := k2.SetRewardPool(ctx2, after); err != nil {
		t.Fatal(err)
	}
	if a, b := claimGas(k1, at), claimGas(k2, ctx2); a != b {
		t.Fatalf("claim gas after the migration %d, same pool without it %d", a, b)
	}
}

// Anchor: the anchor height comes from state (the v3.2.3 done
// height). When it does not match the chain's table entry the anchor is not
// used: a node without a registration time is skipped instead of estimated,
// and a node with one counts from its own registration.
func TestStreamingAnchorHeightMustMatchState(t *testing.T) {
	gates(t, true, true)
	anchor := capLiveAnchors["qorechain-vladi"]
	for _, done := range []int64{anchor.height, anchor.height + 1, 0} {
		k, ctx, bank := setupStreamingKeeper(t, nil)
		plan, planTime := int64(4_300_000), int64(1_795_100_000)
		at := ctx.WithChainID("qorechain-vladi").WithBlockHeight(plan).WithBlockTime(time.Unix(planTime, 0))
		setNode(t, k, at, types.LightNodeInfo{Address: operatorAddr(1), Status: types.NodeStatusActive, RegisteredAt: 3_700_000,
			LastHeartbeat: plan - 100, TotalHeartbeats: 600, ExpectedHeartbeats: 600})
		setNode(t, k, at, types.LightNodeInfo{Address: operatorAddr(2), Status: types.NodeStatusActive, RegisteredAt: 3_600_000,
			RegisteredAtTime: anchor.time - 86_400, LastHeartbeat: plan - 100, TotalHeartbeats: 700, ExpectedHeartbeats: 700})
		bank.set(moduleAddrOf(types.ModuleName), sdkmath.NewInt(100_000_000_000))
		if err := k.SetRewardPool(at, types.RewardPool{Reserved: sdkmath.NewInt(100_000_000_000), Payable: sdkmath.ZeroInt(),
			Outstanding: sdkmath.ZeroInt(), Initialized: true, LastDistributionHeight: plan - 50, LastDistributionTime: planTime - 240}); err != nil {
			t.Fatal(err)
		}
		res, err := k.MigrateRewardStreaming(at, nil, done)
		if err != nil {
			t.Fatal(err)
		}
		lines := map[string]types.RetroCreditNode{}
		for _, l := range res.Nodes {
			lines[l.Address] = l
		}
		if done == anchor.height {
			if _, ok := lines[operatorAddr(1)]; !ok || lines[operatorAddr(2)].StartTime != anchor.time {
				t.Fatalf("matching anchor: %+v skipped %v", res.Nodes, res.Skipped)
			}
			continue
		}
		if res.Skipped[operatorAddr(1)] != "registration time unknown" {
			t.Fatalf("done height %d: node without registration time %+v, skipped %q", done, lines[operatorAddr(1)], res.Skipped[operatorAddr(1)])
		}
		if lines[operatorAddr(2)].StartTime != anchor.time-86_400 {
			t.Fatalf("done height %d: node with registration time starts %d, want its own registration", done, lines[operatorAddr(2)].StartTime)
		}
	}
}
