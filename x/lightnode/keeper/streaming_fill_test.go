package keeper

import (
	"fmt"
	"math/rand"
	"testing"
	"time"

	"cosmossdk.io/log"
	sdkmath "cosmossdk.io/math"
	"cosmossdk.io/store"
	storemetrics "cosmossdk.io/store/metrics"
	storetypes "cosmossdk.io/store/types"

	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/lightnode/types"
)

// ---------------------------------------------------------------------------
// WaterFill invariants under randomized inputs.
// ---------------------------------------------------------------------------

func r25Fill(t *testing.T, k Keeper, ctx sdk.Context, params types.Params, pool types.RewardPool, el []eligibleWeight, offer sdkmath.Int) map[string]sdkmath.Int {
	t.Helper()
	sh := k.waterFill(ctx, params, pool, el, 100, offer)
	out := map[string]sdkmath.Int{}
	for i, e := range el {
		out[e.info.Address] = sh[i]
	}
	return out
}

func TestStreamingWaterFillProperties(t *testing.T) {
	gates(t, true, true)
	k, ctx, _ := setupStreamingKeeper(t, nil)
	now := int64(1_795_100_000)
	ctx = ctx.WithBlockHeight(5_000).WithBlockTime(time.Unix(now, 0))
	params := k.GetParams(ctx)
	pool := types.RewardPool{Initialized: true, LastDistributionHeight: 4_900, LastDistributionTime: now - 480}
	rng := rand.New(rand.NewSource(25))
	worstOver := sdkmath.ZeroInt()
	for iter := 0; iter < 3000; iter++ {
		n := 1 + rng.Intn(40)
		el := make([]eligibleWeight, n)
		for i := range el {
			up := sdkmath.LegacyNewDecWithPrec(int64(80+rng.Intn(21)), 2)
			reg := int64(0)
			if rng.Intn(3) == 0 {
				reg = now - int64(rng.Intn(480))
			}
			stake := sdkmath.NewInt(1_000_000_000).MulRaw(1 + rng.Int63n(1_000_000))
			if rng.Intn(5) == 0 { // equal ratios
				stake = sdkmath.NewInt(5_000_000_000)
				up = sdkmath.LegacyOneDec()
				reg = 0
			}
			el[i] = eligibleWeight{
				info:   types.LightNodeInfo{Address: operatorAddr(i), RegisteredAt: 4_950, RegisteredAtTime: reg},
				weight: sdkmath.LegacyNewDecFromInt(stake).Mul(up),
				uptime: up,
			}
		}
		sumBounds := sdkmath.ZeroInt()
		bounds := map[string]sdkmath.Int{}
		for _, e := range el {
			b := k.nodeBound(ctx, params, pool, e.info, 100, e.uptime)
			bounds[e.info.Address] = b
			sumBounds = sumBounds.Add(b)
		}
		var offer sdkmath.Int
		switch rng.Intn(4) {
		case 0:
			offer = sdkmath.NewInt(rng.Int63n(sumBounds.Int64() + 1))
		case 1:
			offer = sumBounds.MulRaw(1_000_000_000_000) // huge payable
		case 2:
			offer = sumBounds.SubRaw(int64(rng.Intn(5)))
		default:
			offer = sdkmath.NewInt(rng.Int63n(1000))
		}
		if offer.IsNegative() {
			offer = sdkmath.ZeroInt()
		}
		got := r25Fill(t, k, ctx, params, pool, el, offer)
		// permutation invariance
		perm := make([]eligibleWeight, n)
		for i, j := range rng.Perm(n) {
			perm[i] = el[j]
		}
		got2 := r25Fill(t, k, ctx, params, pool, perm, offer)
		sum := sdkmath.ZeroInt()
		allCapped := true
		for a, s := range got {
			if !s.Equal(got2[a]) {
				t.Fatalf("iter %d: order dependent: %s %s vs %s", iter, a, s, got2[a])
			}
			if s.IsNegative() {
				t.Fatalf("iter %d: negative share", iter)
			}
			if s.GT(bounds[a]) {
				if d := s.Sub(bounds[a]); d.GT(worstOver) {
					worstOver = d
				}
			}
			if s.LT(bounds[a]) {
				allCapped = false
			}
			sum = sum.Add(s)
		}
		if sum.GT(offer) {
			t.Fatalf("iter %d: paid %s > offer %s", iter, sum, offer)
		}
		if !allCapped && offer.Sub(sum).GT(sdkmath.NewInt(int64(n))) {
			t.Fatalf("iter %d: leftover %s with an uncapped node (n=%d offer=%s sumBounds=%s)", iter, offer.Sub(sum), n, offer, sumBounds)
		}
	}
	if worstOver.IsPositive() {
		t.Fatalf("a share exceeded its bound by up to %s uqor", worstOver)
	}
}

// Huge N: 10,000 eligible nodes (MaxLightNodes), timing only.
func TestStreamingWaterFillHugeN(t *testing.T) {
	gates(t, true, true)
	k, ctx, _ := setupStreamingKeeper(t, nil)
	now := int64(1_795_100_000)
	ctx = ctx.WithBlockHeight(5_000).WithBlockTime(time.Unix(now, 0))
	params := k.GetParams(ctx)
	pool := types.RewardPool{Initialized: true, LastDistributionHeight: 4_900, LastDistributionTime: now - 480}
	el := make([]eligibleWeight, 10_000)
	for i := range el {
		el[i] = eligibleWeight{info: types.LightNodeInfo{Address: sdk.AccAddress([]byte(fmt.Sprintf("op-%016d", i))).String()},
			weight: sdkmath.LegacyNewDec(int64(1_000_000_000 + i)), uptime: sdkmath.LegacyOneDec()}
	}
	start := time.Now()
	_ = k.waterFill(ctx, params, pool, el, 100, sdkmath.NewInt(1_000_000_000))
	t.Logf("waterFill N=10000: %s", time.Since(start))
}

// ---------------------------------------------------------------------------
// A node whose operator licence was suspended kept earning
// under streaming and was credited by the migration. Now neither.
// ---------------------------------------------------------------------------

type toggleLicence struct{ off map[string]bool }

func (l toggleLicence) HasActiveLicense(_ sdk.Context, a, _ string) bool { return !l.off[a] }

func TestStreamingSuspendedLicenceKeepsEarning(t *testing.T) {
	gates(t, true, true)
	storeKey := storetypes.NewKVStoreKey(types.StoreKey)
	db := dbm.NewMemDB()
	ss := store.NewCommitMultiStore(db, log.NewNopLogger(), storemetrics.NewNoOpMetrics())
	ss.MountStoreWithDB(storeKey, storetypes.StoreTypeIAVL, db)
	if err := ss.LoadLatestVersion(); err != nil {
		t.Fatal(err)
	}
	lic := toggleLicence{off: map[string]bool{}}
	bank := newBankStub()
	k := NewKeeper(codec.NewProtoCodec(codectypes.NewInterfaceRegistry()), storeKey, bank, stakeMap(nil), lic, log.NewNopLogger())
	base := sdk.NewContext(ss, cmtproto.Header{Height: 1, Time: streamTime(1)}, false, log.NewNopLogger())
	if err := k.SetParams(base, types.DefaultParams()); err != nil {
		t.Fatal(err)
	}
	at := func(h int64) sdk.Context { return base.WithBlockHeight(h).WithBlockTime(streamTime(h)) }
	k.EnsureRewardPoolInitialized(at(1))
	a := operatorAddr(1)
	register(t, k, at(100), bank, a, 100)
	// Governance released a reserve: plenty payable.
	bank.add(moduleAddrOf(types.ModuleName), sdkmath.NewInt(1_000_000_000_000))
	if err := k.ReleaseReserve(at(150), sdkmath.NewInt(1), ""); err == nil {
		t.Log("(reserve release path exercised)")
	}
	_ = k.SetRewardPool(at(150), func() types.RewardPool {
		p := k.GetRewardPool(at(150))
		p.Payable = sdkmath.NewInt(1_000_000_000_000)
		return p
	}())
	// Licence suspended at 200.
	lic.off[a] = true
	paid := sdkmath.ZeroInt()
	for h := int64(200); h <= 20_000; h += 100 {
		if h%1000 == 500 {
			_ = k.RecordHeartbeat(at(h), a, h)
		}
		before := k.GetAccumulatedRewards(at(h), a)
		if err := k.EndBlocker(at(h)); err != nil {
			t.Fatal(err)
		}
		paid = paid.Add(k.GetAccumulatedRewards(at(h), a).Sub(before))
	}
	if paid.IsPositive() {
		t.Fatalf("operator with a suspended licence was credited %s uqor over ~%d s of streaming", paid, (20_000-200)*msPerBlockStream/1000)
	}
	// The migration skips it too.
	res, err := k.MigrateRewardStreaming(at(20_100), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Credited.IsPositive() || res.Skipped[a] != "no active operator licence" {
		t.Fatalf("migration credited %s to the suspended operator (skipped %q)", res.Credited, res.Skipped[a])
	}
	// Licence resumed: the node earns again from the next settlement.
	lic.off[a] = false
	before := k.GetAccumulatedRewards(at(20_200), a)
	if err := k.EndBlocker(at(20_200)); err != nil {
		t.Fatal(err)
	}
	if !k.GetAccumulatedRewards(at(20_200), a).GT(before) {
		t.Fatal("a resumed licence does not earn again")
	}
}

// ---------------------------------------------------------------------------
// End-of-span estimate on a chain whose recent blocks are
// slower than the anchor->plan average (mainnet: 4.10 s average since the
// anchor, 4.78 s in November) placed a stopped node's end later than it
// really was. The estimate is now the earlier of the anchor line and the
// node's own registration line.
// ---------------------------------------------------------------------------

func TestStreamingEndEstimateCadenceDrift(t *testing.T) {
	gates(t, true, true)
	k, ctx, _ := setupStreamingKeeper(t, nil)
	anchor := capLiveAnchors["qorechain-vladi"]
	plan := int64(4_300_000)
	// average 4.10 s / block from the anchor
	planTime := anchor.time + (plan-anchor.height)*410/100
	at := ctx.WithChainID("qorechain-vladi").WithBlockHeight(plan).WithBlockTime(time.Unix(planTime, 0))
	params := k.GetParams(at)
	// node stopped beating so that its deadline is 50,000 blocks before the plan
	deadline := plan - 50_000
	last := deadline - params.HeartbeatInterval - params.HeartbeatGracePeriod
	n := types.LightNodeInfo{Address: operatorAddr(1), RegisteredAt: 4_100_000, RegisteredAtTime: planTime - 200_000*478/100,
		LastHeartbeat: last, TotalHeartbeats: 10, ExpectedHeartbeats: 10}
	_, end, _, est, why := retroSpan(at, params, n, anchorFor(at, anchor.height))
	trueEnd := planTime - 50_000*478/100 // recent cadence 4.78 s
	t.Logf("why=%q estimated=%v end=%d trueEnd=%d over=%d s (%.2f QOR at cap)", why, est, end, trueEnd, end-trueEnd,
		float64(end-trueEnd)*2000/float64(types.SecondsPerRewardMonth))
	if end > trueEnd {
		t.Fatalf("end over-estimated by %d s", end-trueEnd)
	}
}
