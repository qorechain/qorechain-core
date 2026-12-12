package keeper

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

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

	"github.com/qorechain/qorechain-core/x/inflation/types"
)

// mintBank is an in-memory bank for the emission path: module balances and
// the supply.
type mintBank struct {
	supply   math.Int
	balances map[string]math.Int
}

func newMintBank(supply int64) *mintBank {
	return &mintBank{supply: math.NewInt(supply), balances: map[string]math.Int{}}
}

func (b *mintBank) bal(m string) math.Int {
	if v, ok := b.balances[m]; ok {
		return v
	}
	return math.ZeroInt()
}

func (b *mintBank) MintCoins(_ context.Context, module string, amt sdk.Coins) error {
	a := amt.AmountOf("uqor")
	b.balances[module] = b.bal(module).Add(a)
	b.supply = b.supply.Add(a)
	return nil
}

func (b *mintBank) SendCoinsFromModuleToModule(_ context.Context, from, to string, amt sdk.Coins) error {
	a := amt.AmountOf("uqor")
	if b.bal(from).LT(a) {
		return errors.New("insufficient funds")
	}
	b.balances[from] = b.bal(from).Sub(a)
	b.balances[to] = b.bal(to).Add(a)
	return nil
}

func (b *mintBank) GetSupply(_ context.Context, _ string) sdk.Coin {
	return sdk.NewCoin("uqor", b.supply)
}

func setupEmission(t *testing.T, bank *mintBank) (Keeper, sdk.Context) {
	t.Helper()
	key := storetypes.NewKVStoreKey(types.StoreKey)
	db := dbm.NewMemDB()
	ms := store.NewCommitMultiStore(db, log.NewNopLogger(), metrics.NewNoOpMetrics())
	ms.MountStoreWithDB(key, storetypes.StoreTypeIAVL, db)
	if err := ms.LoadLatestVersion(); err != nil {
		t.Fatal(err)
	}
	k := NewKeeper(codec.NewProtoCodec(codectypes.NewInterfaceRegistry()), key, bank, log.NewNopLogger())
	ctx := sdk.NewContext(ms, cmtproto.Header{Height: 1, Time: time.Unix(1_800_000_000, 0).UTC()}, false, log.NewNopLogger())
	return k, ctx
}

// v324Switches sets the v3.2.4 gates and inputs for one test.
func v324Switches(t *testing.T, target, tiers bool, bonded int64,
	settle func(ctx sdk.Context, base, mintable math.Int, capped bool, maxPeriod int64, mint func(sdk.Context, math.Int) error) (math.Int, error)) {
	t.Helper()
	prevT, prevS, prevB, prevR, prevH := TargetAPYEnabled, StakingTiersEnabled, BondedTokens, StakerReach, SettleStakingBonus
	TargetAPYEnabled = func(sdk.Context) bool { return target }
	StakingTiersEnabled = func(sdk.Context) bool { return tiers }
	BondedTokens = func(sdk.Context) math.Int { return math.NewInt(bonded) }
	StakerReach = func(sdk.Context) math.LegacyDec { return math.LegacyMustNewDecFromStr("0.47") }
	SettleStakingBonus = settle
	t.Cleanup(func() {
		TargetAPYEnabled, StakingTiersEnabled, BondedTokens, StakerReach, SettleStakingBonus = prevT, prevS, prevB, prevR, prevH
	})
}

func epochParams(mode string) types.Params {
	p := types.DefaultParams()
	p.EpochLength = 43_200
	p.EmissionMode = mode
	if mode == types.EmissionModeFixed {
		f := math.NewInt(16_239_000_000)
		p.FixedEpochEmission = &f
	}
	if mode == types.EmissionModeTargetAPY {
		p.TargetAPYBps = 1667
	}
	c := math.NewInt(590_000_000_000_000)
	p.MaxTotalEmission = &c
	return p
}

// runAtEpoch advances to the next epoch boundary at the given time and mints.
func runAtEpoch(t *testing.T, k Keeper, ctx sdk.Context, at time.Time) sdk.Context {
	t.Helper()
	info := k.GetEpochInfo(ctx)
	ctx = ctx.WithBlockHeight(info.BlockStart + k.GetParams(ctx).EpochLength).WithBlockTime(at).
		WithEventManager(sdk.NewEventManager())
	if err := k.MintEpochEmission(ctx); err != nil {
		t.Fatal(err)
	}
	return ctx
}

func storeBytes(ctx sdk.Context, k Keeper) (string, string) {
	s := ctx.KVStore(k.storeKey)
	return string(s.Get(types.ParamsKey)), string(s.Get(types.CurrentEpochKey))
}

// BELOW THE SWITCH NOTHING CHANGES: with both v3.2.4 features off, an epoch
// mints, stores and emits exactly what it did with the hooks unwired, and the
// bonus settlement is never called.
func TestBelowSwitchEmissionUnchanged(t *testing.T) {
	for _, mode := range []string{types.EmissionModeSchedule, types.EmissionModeFixed} {
		run := func(wire bool) (math.Int, string, string, sdk.Events) {
			bank := newMintBank(4_485_743_877_000_000)
			k, ctx := setupEmission(t, bank)
			if err := k.SetParams(ctx, epochParams(mode)); err != nil {
				t.Fatal(err)
			}
			if wire {
				v324Switches(t, false, false, 1_000_000_000_000_000,
					func(sdk.Context, math.Int, math.Int, bool, int64, func(sdk.Context, math.Int) error) (math.Int, error) {
						t.Fatal("bonus settled below the switch")
						return math.ZeroInt(), nil
					})
			}
			ctx = runAtEpoch(t, k, ctx, time.Unix(1_800_086_400, 0))
			p, e := storeBytes(ctx, k)
			return bank.bal("fee_collector"), p, e, ctx.EventManager().Events()
		}
		amt0, p0, e0, ev0 := run(false)
		amt1, p1, e1, ev1 := run(true)
		if !amt0.Equal(amt1) || p0 != p1 || e0 != e1 {
			t.Fatalf("%s: state differs below the switch:\n%s %s %s\n%s %s %s", mode, amt0, p0, e0, amt1, p1, e1)
		}
		b0, _ := json.Marshal(ev0)
		b1, _ := json.Marshal(ev1)
		if string(b0) != string(b1) {
			t.Fatalf("%s: events differ below the switch:\n%s\n%s", mode, b0, b1)
		}
	}
}

// target_apy mints what the bonded stake needs, sized by the epoch's real
// length from the second epoch on and by its nominal length before.
func TestTargetAPYEmission(t *testing.T) {
	bank := newMintBank(4_000_000_000_000_000)
	k, ctx := setupEmission(t, bank)
	if err := k.SetParams(ctx, epochParams(types.EmissionModeTargetAPY)); err != nil {
		t.Fatal(err)
	}
	bonded := int64(1_000_000_000_000_000)
	v324Switches(t, true, false, bonded, nil)
	reach := math.LegacyMustNewDecFromStr("0.47")

	start := time.Unix(1_800_000_000, 0)
	ctx = runAtEpoch(t, k, ctx, start)
	first := types.TargetAPYEmission(math.NewInt(bonded), 1667, reach, 86_400)
	if got := bank.bal("fee_collector"); !got.Equal(first) {
		t.Fatalf("first epoch: %s, want %s (nominal day)", got, first)
	}
	if info := k.GetEpochInfo(ctx); info.LastEpochTime != start.Unix() {
		t.Fatalf("epoch time not recorded: %d", info.LastEpochTime)
	}

	// A 27.9 hour epoch, as mainnet measures.
	ctx = runAtEpoch(t, k, ctx, start.Add(100_440*time.Second))
	second := types.TargetAPYEmission(math.NewInt(bonded), 1667, reach, 100_440)
	if got := bank.bal("fee_collector").Sub(first); !got.Equal(second) {
		t.Fatalf("second epoch: %s, want %s", got, second)
	}

	// After a long halt the epoch counts at most twice its nominal length.
	before := bank.bal("fee_collector")
	ctx = runAtEpoch(t, k, ctx, start.Add(100_440*time.Second+10*86_400*time.Second))
	third := types.TargetAPYEmission(math.NewInt(bonded), 1667, reach, 2*86_400)
	if got := bank.bal("fee_collector").Sub(before); !got.Equal(third) {
		t.Fatalf("after a halt: %s, want %s", got, third)
	}
	if info := k.GetEpochInfo(ctx); !info.TotalMinted.Equal(first.Add(second).Add(third)) {
		t.Fatalf("total minted %s", info.TotalMinted)
	}

	// The cap still binds.
	p := k.GetParams(ctx)
	c := k.GetEpochInfo(ctx).TotalMinted.Add(math.NewInt(5))
	p.MaxTotalEmission = &c
	if err := k.SetParams(ctx, p); err != nil {
		t.Fatal(err)
	}
	before = bank.bal("fee_collector")
	ctx = runAtEpoch(t, k, ctx, start.Add(200*86_400*time.Second))
	if got := bank.bal("fee_collector").Sub(before); !got.Equal(math.NewInt(5)) {
		t.Fatalf("at the cap: %s, want 5", got)
	}
	_ = ctx
}

// The mode, and any target, is refused by MsgUpdateParams below the switch
// and accepted from it; Validate refuses the mode without a target.
func TestTargetAPYUpdateGatedBySwitch(t *testing.T) {
	k, ctx := setupEmission(t, newMintBank(1))
	msg := &types.MsgUpdateParams{
		Authority:    k.Authority(),
		Schedule:     []types.Tier{{Year: 1, InflationRate: math.LegacyNewDecWithPrec(2, 2)}},
		EpochLength:  43_200,
		Enabled:      true,
		EmissionMode: types.EmissionModeTargetAPY,
		TargetApyBps: 1667,
	}
	v324Switches(t, false, false, 0, nil)
	before, _ := storeBytes(ctx, k)
	if _, err := NewMsgServerImpl(k).UpdateParams(ctx, msg); err == nil {
		t.Fatal("target_apy accepted below the switch")
	}
	// A schedule update carrying a target is refused too.
	sched := *msg
	sched.EmissionMode = types.EmissionModeSchedule
	if _, err := NewMsgServerImpl(k).UpdateParams(ctx, &sched); err == nil {
		t.Fatal("a target accepted below the switch")
	}
	if after, _ := storeBytes(ctx, k); after != before {
		t.Fatal("a refused update wrote params")
	}

	v324Switches(t, true, false, 0, nil)
	if _, err := NewMsgServerImpl(k).UpdateParams(ctx, msg); err != nil {
		t.Fatalf("target_apy refused from the switch: %v", err)
	}
	if p := k.GetParams(ctx); p.Mode() != types.EmissionModeTargetAPY || p.TargetAPYBps != 1667 {
		t.Fatalf("stored %+v", p)
	}
	noTarget := *msg
	noTarget.TargetApyBps = 0
	if _, err := NewMsgServerImpl(k).UpdateParams(ctx, &noTarget); err == nil {
		t.Fatal("target_apy without a target accepted")
	}
	if _, err := NewMsgServerImpl(k).UpdateParams(ctx, &types.MsgUpdateParams{Authority: "qor1nottheauthority"}); err == nil {
		t.Fatal("update from a non-governance authority accepted")
	}
}

// bonusHook settles a fixed request: it mints what it is allowed to and
// reports it, as x/stakingtier does.
type bonusHook struct {
	want      math.Int
	gotBase   math.Int
	gotRemain math.Int
	gotCapped bool
	gotPeriod int64
	calls     int
	fail      bool
}

func (h *bonusHook) settle(ctx sdk.Context, base, mintable math.Int, capped bool, maxPeriod int64, mint func(sdk.Context, math.Int) error) (math.Int, error) {
	h.calls++
	h.gotBase, h.gotRemain, h.gotCapped, h.gotPeriod = base, mintable, capped, maxPeriod
	if h.fail {
		// The in-memory bank is not rolled back with the cache context, so
		// the hook fails before it mints; the real application test covers
		// the rollback of a mint.
		return math.ZeroInt(), errors.New("settlement failed")
	}
	amt := h.want
	if capped && amt.GT(mintable) {
		amt = mintable
	}
	if err := mint(ctx, amt); err != nil {
		return math.ZeroInt(), err
	}
	return amt, nil
}

// The bonus is minted after the base, into the stakingtier account, and
// counted against the same cap; the base is never reduced for it.
func TestStakingBonusSharesTheCap(t *testing.T) {
	bank := newMintBank(4_000_000_000_000_000)
	k, ctx := setupEmission(t, bank)
	p := epochParams(types.EmissionModeFixed)
	base := p.FixedEmission()
	c := base.Add(math.NewInt(1_000)) // room for the base and 1,000 uqor of bonus
	p.MaxTotalEmission = &c
	if err := k.SetParams(ctx, p); err != nil {
		t.Fatal(err)
	}
	hook := &bonusHook{want: math.NewInt(5_000)}
	v324Switches(t, false, true, 0, hook.settle)

	ctx = runAtEpoch(t, k, ctx, time.Unix(1_800_086_400, 0))
	if hook.calls != 1 || !hook.gotBase.Equal(base) || !hook.gotCapped || !hook.gotRemain.Equal(math.NewInt(1_000)) {
		t.Fatalf("hook saw base %s remaining %s capped %v calls %d", hook.gotBase, hook.gotRemain, hook.gotCapped, hook.calls)
	}
	if hook.gotPeriod != 2*86_400 {
		t.Fatalf("max period %d", hook.gotPeriod)
	}
	if got := bank.bal("fee_collector"); !got.Equal(base) {
		t.Fatalf("base reduced: %s", got)
	}
	if got := bank.bal("stakingtier"); !got.Equal(math.NewInt(1_000)) {
		t.Fatalf("bonus minted %s, want 1000 (the cap's remainder)", got)
	}
	info := k.GetEpochInfo(ctx)
	if !info.TotalMinted.Equal(c) {
		t.Fatalf("total minted %s, want the cap %s", info.TotalMinted, c)
	}
	found := false
	for _, ev := range ctx.EventManager().Events() {
		for _, a := range ev.Attributes {
			if ev.Type == "epoch_emission" && a.Key == "bonus_emission" && a.Value == "1000" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("bonus_emission not reported on epoch_emission")
	}

	// At the cap the base mints nothing and the bonus may mint nothing, but it
	// still settles (its own surplus can fund it).
	ctx = runAtEpoch(t, k, ctx, time.Unix(1_800_172_800, 0))
	if hook.calls != 2 || !hook.gotBase.IsZero() || !hook.gotRemain.IsZero() {
		t.Fatalf("at the cap: base %s remaining %s calls %d", hook.gotBase, hook.gotRemain, hook.calls)
	}
	if got := k.GetEpochInfo(ctx).TotalMinted; !got.Equal(c) {
		t.Fatalf("over the cap: %s", got)
	}
}

// A failed settlement leaves the base standing and mints no bonus.
func TestStakingBonusFailureKeepsTheBase(t *testing.T) {
	bank := newMintBank(4_000_000_000_000_000)
	k, ctx := setupEmission(t, bank)
	p := epochParams(types.EmissionModeFixed)
	if err := k.SetParams(ctx, p); err != nil {
		t.Fatal(err)
	}
	hook := &bonusHook{want: math.NewInt(5_000), fail: true}
	v324Switches(t, false, true, 0, hook.settle)
	ctx = runAtEpoch(t, k, ctx, time.Unix(1_800_086_400, 0))
	if got := bank.bal("fee_collector"); !got.Equal(p.FixedEmission()) {
		t.Fatalf("base %s", got)
	}
	if got := bank.bal("stakingtier"); !got.IsZero() {
		t.Fatalf("failed settlement minted %s", got)
	}
	if got := k.GetEpochInfo(ctx).TotalMinted; !got.Equal(p.FixedEmission()) {
		t.Fatalf("total minted %s", got)
	}
}
