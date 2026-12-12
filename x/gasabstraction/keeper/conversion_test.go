package keeper

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"cosmossdk.io/log"
	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"

	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
	"github.com/qorechain/qorechain-core/x/gasabstraction/types"
	"github.com/qorechain/qorechain-core/x/govauth"
)

const usdc = "ibc/0000000000000000000000000000000000000000000000000000000000000001"

// bankMem keeps balances in the context's store (under its own prefix), so a
// cached context's writes are discarded like the real bank's.
type bankMem struct{ key storetypes.StoreKey }

func (b *bankMem) k(a sdk.AccAddress) []byte { return append([]byte("bankmem/"), a...) }

func (b *bankMem) get(ctx context.Context, a sdk.AccAddress) sdk.Coins {
	bz := sdk.UnwrapSDKContext(ctx).KVStore(b.key).Get(b.k(a))
	if bz == nil {
		return sdk.NewCoins()
	}
	c, err := sdk.ParseCoinsNormalized(string(bz))
	if err != nil {
		panic(err)
	}
	return c
}

func (b *bankMem) setBal(ctx context.Context, a sdk.AccAddress, c sdk.Coins) {
	sdk.UnwrapSDKContext(ctx).KVStore(b.key).Set(b.k(a), []byte(c.String()))
}

func (b *bankMem) GetBalance(ctx context.Context, a sdk.AccAddress, d string) sdk.Coin {
	return sdk.NewCoin(d, b.get(ctx, a).AmountOf(d))
}
func (b *bankMem) GetAllBalances(ctx context.Context, a sdk.AccAddress) sdk.Coins {
	return b.get(ctx, a)
}
func (b *bankMem) move(ctx context.Context, from, to sdk.AccAddress, amt sdk.Coins) error {
	have := b.get(ctx, from)
	if !have.IsAllGTE(amt) {
		return errors.New("insufficient funds")
	}
	b.setBal(ctx, from, have.Sub(amt...))
	b.setBal(ctx, to, b.get(ctx, to).Add(amt...))
	return nil
}
func (b *bankMem) SendCoinsFromAccountToModule(ctx context.Context, from sdk.AccAddress, m string, amt sdk.Coins) error {
	return b.move(ctx, from, authtypes.NewModuleAddress(m), amt)
}
func (b *bankMem) SendCoinsFromModuleToModule(ctx context.Context, f, t string, amt sdk.Coins) error {
	return b.move(ctx, authtypes.NewModuleAddress(f), authtypes.NewModuleAddress(t), amt)
}
func (b *bankMem) SendCoinsFromModuleToAccount(ctx context.Context, f string, to sdk.AccAddress, amt sdk.Coins) error {
	return b.move(ctx, authtypes.NewModuleAddress(f), to, amt)
}

// ammMem is one pool that swaps at a fixed price of 20 uqor per unit.
type ammMem struct {
	bank *bankMem
	pool ammtypes.Pool
	fail error
	seen *ammtypes.MsgSwapExactIn
}

func (a *ammMem) GetPool(_ sdk.Context, id uint64) (ammtypes.Pool, bool) {
	return a.pool, id == a.pool.ID
}

func (a *ammMem) SwapExactIn(ctx sdk.Context, msg ammtypes.MsgSwapExactIn) (math.Int, error) {
	a.seen = &msg
	if a.fail != nil {
		return math.ZeroInt(), a.fail
	}
	sender, _ := sdk.AccAddressFromBech32(msg.Sender)
	out := msg.TokenIn.Amount.MulRaw(20)
	if out.LT(msg.MinOut) {
		return math.ZeroInt(), errors.New("slippage")
	}
	if err := a.bank.SendCoinsFromAccountToModule(ctx, sender, "amm", sdk.NewCoins(msg.TokenIn)); err != nil {
		return math.ZeroInt(), err
	}
	return out, a.bank.SendCoinsFromModuleToAccount(ctx, "amm", sender, sdk.NewCoins(sdk.NewCoin("uqor", out)))
}

type env struct {
	k    Keeper
	ctx  sdk.Context
	bank *bankMem
	amm  *ammMem
}

func newEnv(t *testing.T, on bool) env {
	t.Helper()
	key := storetypes.NewKVStoreKey(types.StoreKey)
	ctx := testutil.DefaultContext(key, storetypes.NewTransientStoreKey("t_ga")).WithBlockHeight(RefillIntervalBlocks * 3)
	k := NewKeeper(nil, key, log.NewNopLogger())
	bank := &bankMem{key: key}
	bank.setBal(ctx, authtypes.NewModuleAddress("amm"), sdk.NewCoins(sdk.NewInt64Coin("uqor", 1_000_000_000)))
	amm := &ammMem{bank: bank, pool: ammtypes.Pool{
		ID: 3, Status: ammtypes.PoolStatusActive, TokenA: usdc, TokenB: "uqor",
		ReserveA: math.NewInt(1_000_000), ReserveB: math.NewInt(20_000_000), WeightedAvgPrice: math.LegacyNewDec(20),
	}}
	k.SetConversionDeps(types.ConversionDeps{Bank: bank, AMM: amm})
	cfg := types.DefaultGasAbstractionConfig()
	cfg.AcceptedTokens = append(cfg.AcceptedTokens, types.AcceptedFeeToken{
		Denom: usdc, ConversionRate: "1", PriceSource: types.PriceSourceAMMTWAP, PoolID: 3, MinLiquidity: "1000000", MaxDeviationBps: 200,
	})
	cfg.BlockConversionCap = "1000000"
	if err := k.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	prev := ConversionEnabled
	ConversionEnabled = func(sdk.Context) bool { return on }
	t.Cleanup(func() { ConversionEnabled = prev })
	return env{k: k, ctx: ctx, bank: bank, amm: amm}
}

func TestBlockConversionUsedResetsEachBlock(t *testing.T) {
	e := newEnv(t, true)
	e.k.AddBlockConversionUsed(e.ctx, math.NewInt(5))
	e.k.AddBlockConversionUsed(e.ctx, math.NewInt(7))
	if got := e.k.BlockConversionUsed(e.ctx); !got.Equal(math.NewInt(12)) {
		t.Fatalf("used %s", got)
	}
	if got := e.k.BlockConversionUsed(e.ctx.WithBlockHeight(e.ctx.BlockHeight() + 1)); !got.IsZero() {
		t.Fatalf("next block starts at %s", got)
	}
}

// A copy of the keeper (the module's, the ante decorator's) sees
// dependencies set after it was copied.
func TestConversionDepsSharedAcrossCopies(t *testing.T) {
	key := storetypes.NewKVStoreKey(types.StoreKey)
	k := NewKeeper(nil, key, log.NewNopLogger())
	cp := k
	k.SetConversionDeps(types.ConversionDeps{Bank: &bankMem{key: key}})
	if cp.Deps().Bank == nil {
		t.Fatal("copy did not see the dependencies")
	}
}

func TestRefillSwapsTheFloatsForeignBalance(t *testing.T) {
	e := newEnv(t, true)
	float := FloatAddress()
	e.bank.setBal(e.ctx, float, sdk.NewCoins(sdk.NewInt64Coin(usdc, 1_000), sdk.NewInt64Coin("uqor", 50)))
	if err := e.k.EndBlock(e.ctx); err != nil {
		t.Fatal(err)
	}
	got := e.bank.get(e.ctx, float)
	if !got.AmountOf(usdc).IsZero() || !got.AmountOf("uqor").Equal(math.NewInt(50+20_000)) {
		t.Fatalf("float after refill %s", got)
	}
	// Minimum output: 1,000 x 20 x (1 - 2%).
	if e.amm.seen == nil || !e.amm.seen.MinOut.Equal(math.NewInt(19_600)) || e.amm.seen.Sender != refillAddress().String() {
		t.Fatalf("swap %+v", e.amm.seen)
	}
	if bal := e.bank.get(e.ctx, refillAddress()); !bal.IsZero() {
		t.Fatalf("refill address kept %s", bal)
	}
}

func TestRefillKeepsTokensWhenTheSwapFails(t *testing.T) {
	e := newEnv(t, true)
	float := FloatAddress()
	e.bank.setBal(e.ctx, float, sdk.NewCoins(sdk.NewInt64Coin(usdc, 1_000)))
	e.amm.fail = errors.New("pool paused")
	if err := e.k.EndBlock(e.ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.bank.get(e.ctx, float); !got.AmountOf(usdc).Equal(math.NewInt(1_000)) {
		t.Fatalf("float after a failed refill %s", got)
	}
}

func TestRefillOnlyOnItsIntervalAndSwitch(t *testing.T) {
	for _, tc := range []struct {
		on     bool
		height int64
	}{{false, RefillIntervalBlocks * 3}, {true, RefillIntervalBlocks*3 + 1}} {
		e := newEnv(t, tc.on)
		float := FloatAddress()
		e.bank.setBal(e.ctx, float, sdk.NewCoins(sdk.NewInt64Coin(usdc, 1_000)))
		if err := e.k.EndBlock(e.ctx.WithBlockHeight(tc.height)); err != nil {
			t.Fatal(err)
		}
		if e.amm.seen != nil {
			t.Fatalf("on=%v height=%d: swapped", tc.on, tc.height)
		}
	}
}

func TestMsgUpdateConfig(t *testing.T) {
	e := newEnv(t, true)
	srv := NewMsgServerImpl(e.k)
	cfg := types.FeeConfigFrom(e.k.GetConfig(e.ctx))
	cfg.BlockConversionCap = "5"
	if _, err := srv.UpdateConfig(e.ctx, &types.MsgUpdateConfig{Authority: sdk.AccAddress(bytes.Repeat([]byte{1}, 20)).String(), Config: cfg}); err == nil {
		t.Fatal("non-governance authority accepted")
	}
	bad := cfg
	bad.AcceptedTokens = append([]types.FeeToken{}, cfg.AcceptedTokens...)
	bad.AcceptedTokens[1].MaxDeviationBps = 0
	if _, err := srv.UpdateConfig(e.ctx, &types.MsgUpdateConfig{Authority: govauth.Address(), Config: bad}); err == nil {
		t.Fatal("invalid config accepted")
	}
	renamed := cfg
	renamed.NativeDenom = "ufoo"
	if err := renamed.ToConfig().Validate(); err != nil {
		t.Fatalf("test config must be otherwise valid: %v", err)
	}
	if _, err := srv.UpdateConfig(e.ctx, &types.MsgUpdateConfig{Authority: govauth.Address(), Config: renamed}); err == nil {
		t.Fatal("a change of native_denom was accepted")
	}
	if _, err := srv.UpdateConfig(e.ctx, &types.MsgUpdateConfig{Authority: govauth.Address(), Config: cfg}); err != nil {
		t.Fatal(err)
	}
	if got := e.k.GetConfig(e.ctx).BlockConversionCap; got != "5" {
		t.Fatalf("cap %q", got)
	}

	off := newEnv(t, false)
	if _, err := NewMsgServerImpl(off.k).UpdateConfig(off.ctx, &types.MsgUpdateConfig{Authority: govauth.Address(), Config: cfg}); err == nil {
		t.Fatal("config update accepted below the switch")
	}
}

func TestMsgFundFloat(t *testing.T) {
	e := newEnv(t, true)
	funder := sdk.AccAddress(bytes.Repeat([]byte{4}, 20))
	e.bank.setBal(e.ctx, funder, sdk.NewCoins(sdk.NewInt64Coin("uqor", 1_000), sdk.NewInt64Coin(usdc, 1_000)))
	srv := NewMsgServerImpl(e.k)
	if _, err := srv.FundFloat(e.ctx, &types.MsgFundFloat{Sender: funder.String(), Amount: sdk.NewInt64Coin(usdc, 10)}); err == nil {
		t.Fatal("a non-native float deposit was accepted")
	}
	if _, err := srv.FundFloat(e.ctx, &types.MsgFundFloat{Sender: funder.String(), Amount: sdk.NewInt64Coin("uqor", 600)}); err != nil {
		t.Fatal(err)
	}
	if got := e.bank.get(e.ctx, FloatAddress()).AmountOf("uqor"); !got.Equal(math.NewInt(600)) {
		t.Fatalf("float %s", got)
	}
}

func TestQueryConversionRate(t *testing.T) {
	e := newEnv(t, true)
	q := NewQueryServer(e.k)
	resp, err := q.ConversionRate(e.ctx, &types.QueryConversionRateRequest{Denom: usdc})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Usable || resp.Rate != "20.000000000000000000" || resp.EffectiveRate != "19.400000000000000000" {
		t.Fatalf("resp %+v", resp)
	}
	resp, _ = q.ConversionRate(e.ctx, &types.QueryConversionRateRequest{Denom: "ibc/NOPE"})
	if resp.Usable || resp.Reason == "" {
		t.Fatalf("unknown denom %+v", resp)
	}
	fl, err := q.Float(e.ctx, &types.QueryFloatRequest{})
	if err != nil || fl.Address != FloatAddress().String() || fl.BlockCap != "1000000" {
		t.Fatalf("float %+v %v", fl, err)
	}
}

// From the pool-type pricing switch the query refuses what the fee path
// refuses: a pool that is not constant_product.
func TestQueryConversionRatePoolType(t *testing.T) {
	prev := PoolTypePricingEnabled
	t.Cleanup(func() { PoolTypePricingEnabled = prev })
	for _, tc := range []struct {
		typ    ammtypes.PoolType
		on     bool
		usable bool
	}{
		{ammtypes.PoolTypeStableSwap, false, true},
		{ammtypes.PoolTypeStableSwap, true, false},
		{ammtypes.PoolTypeConstantProduct, true, true},
		{ammtypes.PoolTypeConstantProduct, false, true},
	} {
		e := newEnv(t, true)
		e.amm.pool.Type = tc.typ
		on := tc.on
		PoolTypePricingEnabled = func(sdk.Context) bool { return on }
		resp, err := NewQueryServer(e.k).ConversionRate(e.ctx, &types.QueryConversionRateRequest{Denom: usdc})
		if err != nil {
			t.Fatal(err)
		}
		if resp.Usable != tc.usable || (!tc.usable && resp.Reason == "") {
			t.Fatalf("%s switch=%v: %+v", tc.typ, tc.on, resp)
		}
	}
}
