package keeper

import (
	"context"
	"errors"
	"testing"

	"cosmossdk.io/log"
	"cosmossdk.io/math"
	"cosmossdk.io/store"
	"cosmossdk.io/store/metrics"
	storetypes "cosmossdk.io/store/types"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"

	"github.com/qorechain/qorechain-core/x/burn/types"
)

// flakyBank refuses the next treasury transfer when failNext is set.
type flakyBank struct {
	*bankStub
	failNext bool
}

func (b *flakyBank) SendCoinsFromModuleToModule(ctx context.Context, from, to string, amt sdk.Coins) error {
	if b.failNext {
		b.failNext = false
		return errors.New("treasury transfer refused")
	}
	return b.bankStub.SendCoinsFromModuleToModule(ctx, from, to, amt)
}

func milestoneKeeper(t *testing.T) (Keeper, sdk.Context, *flakyBank) {
	t.Helper()
	key := storetypes.NewKVStoreKey(types.StoreKey)
	db := dbm.NewMemDB()
	ms := store.NewCommitMultiStore(db, log.NewNopLogger(), metrics.NewNoOpMetrics())
	ms.MountStoreWithDB(key, storetypes.StoreTypeIAVL, db)
	if err := ms.LoadLatestVersion(); err != nil {
		t.Fatal(err)
	}
	bank := &flakyBank{bankStub: newBankStub()}
	bank.set(authtypes.NewModuleAddress("protocolpool"), math.NewInt(1_000))
	k := NewKeeper(codec.NewProtoCodec(codectypes.NewInterfaceRegistry()), key, bank,
		liabilityStub{owed: math.ZeroInt()}, authtypes.NewModuleAddress("gov").String(), log.NewNopLogger())
	ctx := sdk.NewContext(ms, cmtproto.Header{Height: 10}, false, log.NewNopLogger())
	p := types.DefaultParams()
	p.Enabled = true
	p.MilestoneBurnSchedule = []types.MilestoneBurnTier{
		{TxThreshold: 100, BurnAmount: math.NewInt(10)},
		{TxThreshold: 200, BurnAmount: math.NewInt(20)},
	}
	if err := k.SetParams(ctx, p); err != nil {
		t.Fatal(err)
	}
	return k, ctx, bank
}

func withMilestoneRetry(t *testing.T, on bool) {
	t.Helper()
	prev := MilestoneRetryEnabled
	MilestoneRetryEnabled = func(sdk.Context) bool { return on }
	t.Cleanup(func() { MilestoneRetryEnabled = prev })
}

// Below the switch: a tier whose treasury transfer fails in the block that
// crosses it is never tried again, and the next tier still fires. This is the
// historical behaviour and must replay unchanged.
func TestMilestoneFailedTierSkippedBelowSwitch(t *testing.T) {
	withMilestoneRetry(t, false)
	k, ctx, bank := milestoneKeeper(t)
	bank.failNext = true
	if err := k.CheckMilestoneBurn(ctx, 150); err != nil {
		t.Fatal(err)
	}
	if err := k.CheckMilestoneBurn(ctx, 100); err != nil {
		t.Fatal(err)
	}
	st := k.GetMilestoneState(ctx)
	if st.CumulativeTxCount != 250 || st.LastTriggeredIndex != 1 {
		t.Fatalf("state %+v", st)
	}
	if got := k.GetBurnStats(ctx).TotalBurned; !got.Equal(math.NewInt(20)) {
		t.Fatalf("burned %s, want only the second tier (20)", got)
	}
}

// From the switch: the failed tier is retried with the next block and the
// tiers burn once each, in order.
func TestMilestoneFailedTierRetriedFromSwitch(t *testing.T) {
	withMilestoneRetry(t, true)
	k, ctx, bank := milestoneKeeper(t)
	bank.failNext = true
	if err := k.CheckMilestoneBurn(ctx, 150); err != nil {
		t.Fatal(err)
	}
	if st := k.GetMilestoneState(ctx); st.LastTriggeredIndex != -1 {
		t.Fatalf("failed tier recorded as triggered: %+v", st)
	}
	if err := k.CheckMilestoneBurn(ctx, 100); err != nil {
		t.Fatal(err)
	}
	st := k.GetMilestoneState(ctx)
	if st.CumulativeTxCount != 250 || st.LastTriggeredIndex != 1 {
		t.Fatalf("state %+v", st)
	}
	if got := k.GetBurnStats(ctx).TotalBurned; !got.Equal(math.NewInt(30)) {
		t.Fatalf("burned %s, want both tiers (30)", got)
	}
	// Nothing more to do: no double burn.
	if err := k.CheckMilestoneBurn(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if got := k.GetBurnStats(ctx).TotalBurned; !got.Equal(math.NewInt(30)) {
		t.Fatalf("burned again: %s", got)
	}
}
