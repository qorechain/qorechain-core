package keeper

import (
	"context"
	"testing"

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

// --- test doubles -----------------------------------------------------------

// alwaysLicensed satisfies LicenseKeeper: every operator holds the light-node
// operator licence, so registration is not gated in these tests.
type alwaysLicensed struct{}

func (alwaysLicensed) HasActiveLicense(sdk.Context, string, string) bool { return true }

// stakingStub satisfies StakingKeeper with a constant bonded amount, comfortably
// above the module's MinDelegatedStake.
type stakingStub struct{}

func (stakingStub) GetDelegatorBonded(_ context.Context, _ sdk.AccAddress) (sdkmath.Int, error) {
	return sdkmath.NewInt(10_000_000_000), nil
}

// --- harness ----------------------------------------------------------------

func setupLightnodeKeeper(t *testing.T) (Keeper, sdk.Context) {
	t.Helper()

	storeKey := storetypes.NewKVStoreKey(types.StoreKey)
	db := dbm.NewMemDB()
	stateStore := store.NewCommitMultiStore(db, log.NewNopLogger(), storemetrics.NewNoOpMetrics())
	stateStore.MountStoreWithDB(storeKey, storetypes.StoreTypeIAVL, db)
	if err := stateStore.LoadLatestVersion(); err != nil {
		t.Fatalf("load latest version: %v", err)
	}

	cdc := codec.NewProtoCodec(codectypes.NewInterfaceRegistry())
	logger := log.NewNopLogger()

	// bankKeeper is nil on purpose: the keeper skips the registration fee when
	// it has no bank, which keeps these tests focused on the uptime accounting.
	k := NewKeeper(cdc, storeKey, nil, stakingStub{}, alwaysLicensed{}, logger)

	ctx := sdk.NewContext(stateStore, cmtproto.Header{Height: 1}, false, logger)
	if err := k.SetParams(ctx, types.DefaultParams()); err != nil {
		t.Fatalf("SetParams: %v", err)
	}
	return k, ctx
}

func testAddr() string { return sdk.AccAddress([]byte("lightnode-operator-1")).String() }

// registerAt registers a node at the given height and returns its address.
func registerAt(t *testing.T, k Keeper, ctx sdk.Context, height int64) string {
	t.Helper()
	addr := testAddr()
	err := k.RegisterLightNode(ctx.WithBlockHeight(height), types.LightNodeInfo{
		Address:            addr,
		NodeType:           types.NodeTypeSX,
		Version:            "v1",
		Status:             types.NodeStatusActive,
		DelegatedStake:     "0",
		AccumulatedRewards: "0",
	})
	if err != nil {
		t.Fatalf("RegisterLightNode at %d: %v", height, err)
	}
	return addr
}

func beat(t *testing.T, k Keeper, ctx sdk.Context, addr string, height int64) {
	t.Helper()
	if err := k.RecordHeartbeat(ctx.WithBlockHeight(height), addr, height); err != nil {
		t.Fatalf("RecordHeartbeat at %d: %v", height, err)
	}
}

func setInterval(t *testing.T, k Keeper, ctx sdk.Context, interval int64) {
	t.Helper()
	p := k.GetParams(ctx)
	p.HeartbeatInterval = interval
	if err := k.SetParams(ctx, p); err != nil {
		t.Fatalf("SetParams(interval=%d): %v", interval, err)
	}
}

// uptime mirrors the reward-eligibility maths in rewards.go.
func uptime(t *testing.T, k Keeper, ctx sdk.Context, addr string) sdkmath.LegacyDec {
	t.Helper()
	info, found := k.GetLightNode(ctx, addr)
	if !found {
		t.Fatalf("light node %s not found", addr)
	}
	if info.ExpectedHeartbeats == 0 {
		return sdkmath.LegacyOneDec()
	}
	f := sdkmath.LegacyNewDec(int64(info.TotalHeartbeats)).
		Quo(sdkmath.LegacyNewDec(int64(info.ExpectedHeartbeats)))
	if f.GT(sdkmath.LegacyOneDec()) {
		return sdkmath.LegacyOneDec()
	}
	return f
}

func expectedOf(t *testing.T, k Keeper, ctx sdk.Context, addr string) uint64 {
	t.Helper()
	info, found := k.GetLightNode(ctx, addr)
	if !found {
		t.Fatalf("light node %s not found", addr)
	}
	return info.ExpectedHeartbeats
}

// --- tests ------------------------------------------------------------------

// A node with a perfect record must keep its uptime when governance HALVES the
// heartbeat interval. Recomputing expectation from the whole history at the new
// cadence would double it and drop every honest operator below the reward floor.
func TestUptimeUnchangedWhenGovernanceLowersHeartbeatInterval(t *testing.T) {
	k, ctx := setupLightnodeKeeper(t)
	addr := registerAt(t, k, ctx, 1000)

	// Ten perfect beats at the registered cadence of 1000 blocks.
	for h := int64(2000); h <= 11000; h += 1000 {
		beat(t, k, ctx, addr, h)
	}

	before := uptime(t, k, ctx, addr)
	if !before.Equal(sdkmath.LegacyOneDec()) {
		t.Fatalf("precondition: expected perfect uptime before the param change, got %s", before)
	}

	// Governance halves the cadence.
	setInterval(t, k, ctx, 500)

	// The operator keeps up, beating at the new cadence.
	beat(t, k, ctx, addr, 11500)

	after := uptime(t, k, ctx, addr)
	if !after.Equal(before) {
		t.Fatalf("uptime changed across a governance param change: before=%s after=%s "+
			"(expected_heartbeats=%d)", before, after, expectedOf(t, k, ctx, addr))
	}

	if after.LT(k.GetParams(ctx).MinUptimeForRewards) {
		t.Fatalf("node fell below the reward floor purely from a param change: %s", after)
	}
}

// Raising the interval must not retroactively forgive expectation already
// accrued: history stays rated at the interval that was in force when it happened.
func TestRaisingHeartbeatIntervalDoesNotRewriteAccruedExpectation(t *testing.T) {
	k, ctx := setupLightnodeKeeper(t)
	addr := registerAt(t, k, ctx, 1000)

	// Two beats at the 1000-block cadence, then the operator goes dark.
	beat(t, k, ctx, addr, 2000)
	beat(t, k, ctx, addr, 3000)

	accruedBefore := expectedOf(t, k, ctx, addr)
	if accruedBefore != 2 {
		t.Fatalf("precondition: want 2 expected heartbeats, got %d", accruedBefore)
	}

	// Governance relaxes the cadence to 5000 blocks while the node is offline.
	setInterval(t, k, ctx, 5000)

	// The node reappears 18000 blocks later.
	beat(t, k, ctx, addr, 21000)

	// The 1000->3000 span keeps its 2 expected beats; the 3000->21000 span
	// accrues 18000/5000 = 3 at the new cadence. Total 5, not the 4 you get by
	// re-rating the whole history at 5000.
	if got := expectedOf(t, k, ctx, addr); got != 5 {
		t.Fatalf("expected_heartbeats = %d, want 5 (2 accrued at the old cadence + 3 at the new)", got)
	}
}

// With the interval never touched, accrual must stay bit-for-bit identical to
// the historical formula floor((height - registered_at) / interval).
func TestExpectedHeartbeatsMatchHistoricalFormulaWhenIntervalIsConstant(t *testing.T) {
	k, ctx := setupLightnodeKeeper(t)
	const interval = int64(1000)
	const registered = int64(1000)
	addr := registerAt(t, k, ctx, registered)

	for _, h := range []int64{2500, 4000, 9900, 12000} {
		beat(t, k, ctx, addr, h)
		want := uint64((h - registered) / interval)
		if got := expectedOf(t, k, ctx, addr); got != want {
			t.Fatalf("at height %d: expected_heartbeats = %d, want %d", h, got, want)
		}
	}
}

// Beating just under twice the interval must accrue two expected beats, not one.
// Forgiving the sub-interval remainder on every beat would let a node running at
// half the required cadence report perfect uptime.
func TestOffCadenceBeatsDoNotForgiveExpectation(t *testing.T) {
	k, ctx := setupLightnodeKeeper(t)
	addr := registerAt(t, k, ctx, 0)

	for i := int64(1); i <= 5; i++ {
		beat(t, k, ctx, addr, i*1999)
	}

	// 5 beats over 9995 blocks at a 1000-block cadence: 9 expected.
	if got := expectedOf(t, k, ctx, addr); got != 9 {
		t.Fatalf("expected_heartbeats = %d, want 9", got)
	}
	if u := uptime(t, k, ctx, addr); u.GT(sdkmath.LegacyMustNewDecFromStr("0.6")) {
		t.Fatalf("uptime %s too generous for a node beating at half cadence", u)
	}
}

// A record written before the accrual cursor existed (or a genesis file that
// omits it) carries a zero cursor. Accrual must then start from the node's
// registration height, not from block zero.
func TestZeroAccrualCursorFallsBackToRegistrationHeight(t *testing.T) {
	k, ctx := setupLightnodeKeeper(t)
	addr := testAddr()

	// A pre-existing record: registered at 50000, one beat already logged,
	// no ExpectedAccruedThrough.
	if err := k.setLightNode(ctx, types.LightNodeInfo{
		Address:                addr,
		NodeType:               types.NodeTypeSX,
		Version:                "v1",
		Status:                 types.NodeStatusActive,
		RegisteredAt:           50000,
		LastHeartbeat:          51000,
		TotalHeartbeats:        1,
		ExpectedHeartbeats:     1,
		DelegatedStake:         "0",
		AccumulatedRewards:     "0",
		ExpectedAccruedThrough: 0,
	}); err != nil {
		t.Fatalf("setLightNode: %v", err)
	}

	beat(t, k, ctx, addr, 52000)

	// From 50000 (registration) to 52000 at a 1000-block cadence: 2 expected.
	// Falling back to block zero would charge 52.
	if got := expectedOf(t, k, ctx, addr); got != 2 {
		t.Fatalf("expected_heartbeats = %d, want 2", got)
	}
}
