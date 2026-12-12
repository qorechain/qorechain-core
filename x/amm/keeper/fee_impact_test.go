package keeper

import (
	"errors"
	"math/big"
	"testing"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	protocolpooltypes "github.com/cosmos/cosmos-sdk/x/protocolpool/types"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
	burntypes "github.com/qorechain/qorechain-core/x/burn/types"
)

// ----- protocol fee -----

type feeCase struct {
	e        *ammEnv
	recorded math.Int
	before   ammtypes.Pool
	after    ammtypes.Pool
}

// swapUqorIn swaps 1,000,000 uqor into a uqor/uzzz CP pool.
func swapUqorIn(t *testing.T, swapFee, protFee uint32) feeCase {
	t.Helper()
	e := newAMMEnv(t)
	e.setParams(t, func(p *ammtypes.Params) { p.SwapFeeBps, p.ProtocolFeeBps, p.MaxSwapImpactBps = swapFee, protFee, 0 })
	c := feeCase{e: e, recorded: math.ZeroInt()}
	RecordProtocolFee = func(_ sdk.Context, amt math.Int) error { c.recorded = c.recorded.Add(amt); return nil }
	e.setPool(t, 1, ammtypes.PoolTypeConstantProduct, 0, coin("uqor", 1_000_000_000_000), coin("uzzz", 1_000_000_000_000))
	c.before = e.pool(t, 1)
	u := addr(0x31)
	e.bank.fund(u.String(), coin("uqor", 1_000_000))
	if _, err := e.k.SwapExactIn(e.ctx, ammtypes.MsgSwapExactIn{Sender: u.String(), PoolID: 1, TokenIn: coin("uqor", 1_000_000), DenomOut: "uzzz", MinOut: math.ZeroInt()}); err != nil {
		t.Fatal(err)
	}
	c.after = e.pool(t, 1)
	e.checkBooks(t)
	return c
}

func feeCollector(e *ammEnv, denom string) math.Int {
	return e.bank.balance(modAddr(authtypes.FeeCollectorName)).AmountOf(denom)
}

func TestProtocolFeeUqor(t *testing.T) {
	t.Run("on: 30/10 bps", func(t *testing.T) {
		gates(t, true, true, true)
		c := swapUqorIn(t, 30, 10)
		if d := c.after.ReserveA.Sub(c.before.ReserveA); !d.Equal(math.NewInt(999_000)) {
			t.Fatalf("reserve grew by %s, want 999000", d)
		}
		if got := feeCollector(c.e, "uqor"); !got.Equal(math.NewInt(1_000)) {
			t.Fatalf("fee collector got %s, want 1000", got)
		}
		if !c.recorded.Equal(math.NewInt(1_000)) {
			t.Fatalf("x/burn attribution recorded %s, want 1000", c.recorded)
		}
	})
	t.Run("on: protocol share 0", func(t *testing.T) {
		gates(t, true, true, true)
		c := swapUqorIn(t, 30, 0)
		if d := c.after.ReserveA.Sub(c.before.ReserveA); !d.Equal(math.NewInt(1_000_000)) {
			t.Fatalf("reserve grew by %s", d)
		}
		if !feeCollector(c.e, "uqor").IsZero() || !c.recorded.IsZero() {
			t.Fatal("a zero protocol share still sent coins")
		}
	})
	t.Run("on: protocol share equals the swap fee", func(t *testing.T) {
		gates(t, true, true, true)
		c := swapUqorIn(t, 30, 30)
		if got := feeCollector(c.e, "uqor"); !got.Equal(math.NewInt(3_000)) {
			t.Fatalf("fee collector got %s, want 3000", got)
		}
	})
	t.Run("off: the whole input stays in the pool", func(t *testing.T) {
		gates(t, true, false, true)
		c := swapUqorIn(t, 30, 10)
		if d := c.after.ReserveA.Sub(c.before.ReserveA); !d.Equal(math.NewInt(1_000_000)) {
			t.Fatalf("reserve grew by %s", d)
		}
		if !feeCollector(c.e, "uqor").IsZero() || !c.recorded.IsZero() {
			t.Fatal("fee left the pool with the switch off")
		}
	})
	t.Run("legacy handler", func(t *testing.T) {
		legacyGates(t)
		c := swapUqorIn(t, 30, 10)
		if d := c.after.ReserveA.Sub(c.before.ReserveA); !d.Equal(math.NewInt(1_000_000)) {
			t.Fatalf("reserve grew by %s", d)
		}
		if !feeCollector(c.e, "uqor").IsZero() {
			t.Fatal("historical handler moved a fee")
		}
	})
}

// A protocol fee in any other denomination goes to the community pool, never
// to the fee collector (whose every denomination becomes staking rewards).
func TestProtocolFeeOtherDenom(t *testing.T) {
	gates(t, true, true, true)
	e := newAMMEnv(t)
	e.setParams(t, func(p *ammtypes.Params) { p.MaxSwapImpactBps = 0 })
	recorded := false
	RecordProtocolFee = func(sdk.Context, math.Int) error { recorded = true; return nil }
	e.setPool(t, 1, ammtypes.PoolTypeConstantProduct, 0, coin("uqor", 1_000_000_000_000), coin("uzzz", 1_000_000_000_000))
	u := addr(0x32)
	e.bank.fund(u.String(), coin("uzzz", 1_000_000))
	if _, err := e.k.SwapExactIn(e.ctx, ammtypes.MsgSwapExactIn{Sender: u.String(), PoolID: 1, TokenIn: coin("uzzz", 1_000_000), DenomOut: "uqor", MinOut: math.ZeroInt()}); err != nil {
		t.Fatal(err)
	}
	if got := e.bank.balance(modAddr(protocolpooltypes.ModuleName)).AmountOf("uzzz"); !got.Equal(math.NewInt(1_000)) {
		t.Fatalf("community pool got %s uzzz", got)
	}
	if !e.bank.balance(modAddr(authtypes.FeeCollectorName)).IsZero() || recorded {
		t.Fatal("non-uqor protocol fee reached the fee collector or the burn record")
	}
	e.checkBooks(t)
}

// A trade too small to owe a whole unit of protocol fee moves nothing extra;
// exact-out collects the same share.
func TestProtocolFeeTinyAndExactOut(t *testing.T) {
	gates(t, true, true, false)
	e := newAMMEnv(t)
	e.setPool(t, 1, ammtypes.PoolTypeConstantProduct, 0, coin("uqor", 1_000_000_000_000), coin("uzzz", 1_000_000_000_000))
	u := addr(0x33)
	e.bank.fund(u.String(), coin("uqor", 10_000_000))
	if _, err := e.k.SwapExactIn(e.ctx, ammtypes.MsgSwapExactIn{Sender: u.String(), PoolID: 1, TokenIn: coin("uqor", 999), DenomOut: "uzzz", MinOut: math.ZeroInt()}); err != nil {
		t.Fatal(err)
	}
	if !feeCollector(e, "uqor").IsZero() {
		t.Fatalf("tiny trade paid %s", feeCollector(e, "uqor"))
	}
	in, err := e.k.SwapExactOut(e.ctx, ammtypes.MsgSwapExactOut{Sender: u.String(), PoolID: 1, DenomIn: "uqor", TokenOut: coin("uzzz", 1_000_000), MaxIn: math.NewInt(2_000_000)})
	if err != nil {
		t.Fatal(err)
	}
	if want := in.MulRaw(10).QuoRaw(10000); !feeCollector(e, "uqor").Equal(want) {
		t.Fatalf("exact out paid %s protocol fee, want %s", feeCollector(e, "uqor"), want)
	}
	e.checkBooks(t)
}

// The pool creation fee is recorded as an AMM burn from the switch on; if
// x/burn refuses, pool creation still works and the fee is still burned.
func TestPoolCreationFeeBurn(t *testing.T) {
	fee := ammtypes.DefaultParams().PoolCreationFee
	t.Run("through x/burn", func(t *testing.T) {
		fixedGates(t)
		e := newAMMEnv(t)
		var burned math.Int
		BurnPoolCreationFee = func(ctx sdk.Context, amt math.Int) error {
			burned = amt
			return e.bank.BurnCoins(ctx, burntypes.ModuleName, sdk.NewCoins(sdk.NewCoin("uqor", amt)))
		}
		e.createPool(t, addr(0x01), coin("uaa", 1_000_000), coin("uqor", 1_000_000), ammtypes.PoolTypeConstantProduct, 0)
		if !burned.Equal(fee) || !e.bank.burnedCoins().AmountOf("uqor").Equal(fee) {
			t.Fatalf("burned %v via x/burn, bank burned %s", burned, e.bank.burnedCoins())
		}
		e.checkBooks(t)
	})
	t.Run("x/burn refuses", func(t *testing.T) {
		fixedGates(t)
		e := newAMMEnv(t)
		BurnPoolCreationFee = func(sdk.Context, math.Int) error { return burntypes.ErrBurnDisabled }
		e.createPool(t, addr(0x01), coin("uaa", 1_000_000), coin("uqor", 1_000_000), ammtypes.PoolTypeConstantProduct, 0)
		if !e.bank.burnedCoins().AmountOf("uqor").Equal(fee) {
			t.Fatalf("fallback burned %s", e.bank.burnedCoins())
		}
		if !e.bank.balance(modAddr(burntypes.ModuleName)).IsZero() {
			t.Fatal("fee left stranded in the burn module")
		}
	})
	t.Run("switch off", func(t *testing.T) {
		legacyGates(t)
		e := newAMMEnv(t)
		called := false
		BurnPoolCreationFee = func(sdk.Context, math.Int) error { called = true; return nil }
		e.createPool(t, addr(0x01), coin("uaa", 1_000_000), coin("uqor", 1_000_000), ammtypes.PoolTypeConstantProduct, 0)
		if called || !e.bank.burnedCoins().AmountOf("uqor").Equal(fee) {
			t.Fatal("historical path must burn directly")
		}
	})
}

// ----- max_swap_impact_bps -----

func impactEnv(t *testing.T, typ ammtypes.PoolType, ra, rb int64, capBps uint32) (*ammEnv, sdk.AccAddress) {
	t.Helper()
	e := newAMMEnv(t)
	e.setParams(t, func(p *ammtypes.Params) { p.MaxSwapImpactBps = capBps })
	e.setPool(t, 1, typ, 100, coin("uaa", ra), coin("ubb", rb))
	u := addr(0x41)
	e.bank.fund(u.String(), coin("uaa", 1_000_000_000_000), coin("ubb", 1_000_000_000_000))
	return e, u
}

// grossFor returns the gross input whose after-fee part is dxAfter at 30 bps.
func grossFor(dxAfter int64) int64 { return (dxAfter*10000 + 9969) / 9970 }

func TestImpactCapCP(t *testing.T) {
	swap := func(e *ammEnv, u sdk.AccAddress, dx int64) error {
		return e.tx(func(ctx sdk.Context) error {
			_, err := e.k.SwapExactIn(ctx, ammtypes.MsgSwapExactIn{Sender: u.String(), PoolID: 1, TokenIn: coin("uaa", dx), DenomOut: "ubb", MinOut: math.OneInt()})
			return err
		})
	}
	t.Run("5.2% passes, 5.4% fails", func(t *testing.T) {
		fixedGates(t)
		e, u := impactEnv(t, ammtypes.PoolTypeConstantProduct, 1_000_000_000, 1_000_000_000, 500)
		if err := swap(e, u, grossFor(54_000_000)); !errors.Is(err, ammtypes.ErrPriceImpactExceeded) {
			t.Fatalf("5.4%%: %v", err)
		}
		if err := swap(e, u, grossFor(52_000_000)); err != nil {
			t.Fatalf("5.2%%: %v", err)
		}
	})
	t.Run("cap 0 disables", func(t *testing.T) {
		fixedGates(t)
		e, u := impactEnv(t, ammtypes.PoolTypeConstantProduct, 1_000_000_000, 1_000_000_000, 0)
		if err := swap(e, u, 500_000_000); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("switch off", func(t *testing.T) {
		gates(t, true, true, false)
		e, u := impactEnv(t, ammtypes.PoolTypeConstantProduct, 1_000_000_000, 1_000_000_000, 500)
		if err := swap(e, u, 500_000_000); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("legacy handler", func(t *testing.T) {
		legacyGates(t)
		e, u := impactEnv(t, ammtypes.PoolTypeConstantProduct, 1_000_000_000, 1_000_000_000, 500)
		if err := swap(e, u, 500_000_000); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("exact out", func(t *testing.T) {
		fixedGates(t)
		e, u := impactEnv(t, ammtypes.PoolTypeConstantProduct, 1_000_000_000, 1_000_000_000, 500)
		out := func(dy int64) error {
			return e.tx(func(ctx sdk.Context) error {
				_, err := e.k.SwapExactOut(ctx, ammtypes.MsgSwapExactOut{Sender: u.String(), PoolID: 1, DenomIn: "uaa", TokenOut: coin("ubb", dy), MaxIn: math.NewInt(900_000_000)})
				return err
			})
		}
		// dy/dxAfter = (y-dy)/x: 5.4% below at dy = 54e6, 5.2% at 52e6.
		if err := out(54_000_000); !errors.Is(err, ammtypes.ErrPriceImpactExceeded) {
			t.Fatalf("exact out 5.4%%: %v", err)
		}
		if err := out(49_000_000); err != nil {
			t.Fatalf("exact out 4.9%%: %v", err)
		}
	})
}

// A StableSwap pool near balance takes a far larger trade under the same cap.
func TestImpactCapStable(t *testing.T) {
	fixedGates(t)
	e, u := impactEnv(t, ammtypes.PoolTypeStableSwap, 1_000_000_000, 1_000_000_000, 500)
	if _, err := e.k.SwapExactIn(e.ctx, ammtypes.MsgSwapExactIn{Sender: u.String(), PoolID: 1, TokenIn: coin("uaa", 300_000_000), DenomOut: "ubb", MinOut: math.OneInt()}); err != nil {
		t.Fatalf("30%% of reserve on A=100: %v", err)
	}
	e2, u2 := impactEnv(t, ammtypes.PoolTypeStableSwap, 1_000_000_000, 1_000_000_000, 500)
	if _, err := e2.k.SwapExactIn(e2.ctx, ammtypes.MsgSwapExactIn{Sender: u2.String(), PoolID: 1, TokenIn: coin("uaa", 3_000_000_000), DenomOut: "ubb", MinOut: math.OneInt()}); !errors.Is(err, ammtypes.ErrPriceImpactExceeded) {
		t.Fatalf("300%% of reserve: %v", err)
	}
}

// The analytic StableSwap marginal price agrees with a finite difference of the
// solver itself.
func TestStableMarginalPriceMatchesSolver(t *testing.T) {
	r := newRand(5)
	for i := 0; i < 300; i++ {
		p := stablePool(r.amount(14, 22), r.amount(14, 22), uint32(1+r.Intn(5000)))
		x, y := orient(p, true)
		D := stableD(x, y, p.AmplificationCoefficient)
		num, den := marginalPrice(p, x, y, D)
		// Probe with a trade of 1e-6 of the input reserve, no fee.
		probe := new(bigInt).Quo(x, bigFromInt(1_000_000))
		if probe.Sign() == 0 {
			continue
		}
		yNew := stableY(new(bigInt).Add(x, probe), D, p.AmplificationCoefficient)
		dy := new(bigInt).Sub(y, yNew)
		// |dy/probe - num/den| <= 0.1% of num/den
		lhs := new(bigInt).Mul(dy, den)
		rhs := new(bigInt).Mul(probe, num)
		diff := new(bigInt).Sub(lhs, rhs)
		diff.Abs(diff)
		if diff.Mul(diff, bigFromInt(1000)).Cmp(rhs) > 0 {
			t.Fatalf("pool %s/%s A=%d: finite difference %s/%s vs marginal %s/%s", x, y, p.AmplificationCoefficient, dy, probe, num, den)
		}
	}
}

// A pool pairing a 6-decimal and an 18-decimal token pays out single-digit
// amounts; the floor alone must not trip the cap.
func TestImpactCapSkewedDecimals(t *testing.T) {
	fixedGates(t)
	e := newAMMEnv(t)
	e.setPool(t, 1, ammtypes.PoolTypeConstantProduct, 0, bigCoin("aeth", "1000000000000000000000000"), coin("uqor", 1_000_000_000_000))
	u := addr(0x42)
	e.bank.fund(u.String(), bigCoin("aeth", "100000000000000"))
	out, err := e.k.SwapExactIn(e.ctx, ammtypes.MsgSwapExactIn{Sender: u.String(), PoolID: 1, TokenIn: bigCoin("aeth", "9980000000000"), DenomOut: "uqor", MinOut: math.OneInt()})
	if err != nil {
		t.Fatalf("9-unit output refused: %v", err)
	}
	if out.GT(math.NewInt(9)) {
		t.Fatalf("test expects a single-digit output, got %s", out)
	}
}

// Sandwich: a trade placed in front of a victim in the same block moves the
// price. A victim with no bound (min_out 0) is refused; one with a bound is
// judged by that bound; in the next block the new price is the reference.
func TestImpactCapBlockOpenReference(t *testing.T) {
	fixedGates(t)
	e, u := impactEnv(t, ammtypes.PoolTypeConstantProduct, 1_000_000_000, 1_000_000_000, 500)
	attacker := addr(0x43)
	e.bank.fund(attacker.String(), coin("uaa", 1_000_000_000))
	front := func() {
		if _, err := e.k.SwapExactIn(e.ctx, ammtypes.MsgSwapExactIn{Sender: attacker.String(), PoolID: 1, TokenIn: coin("uaa", grossFor(50_000_000)), DenomOut: "ubb", MinOut: math.OneInt()}); err != nil {
			t.Fatalf("front-run: %v", err)
		}
	}
	victim := func(minOut int64) error {
		return e.tx(func(ctx sdk.Context) error {
			_, err := e.k.SwapExactIn(ctx, ammtypes.MsgSwapExactIn{Sender: u.String(), PoolID: 1, TokenIn: coin("uaa", 10_000_000), DenomOut: "ubb", MinOut: math.NewInt(minOut)})
			return err
		})
	}
	front()
	if err := victim(0); !errors.Is(err, ammtypes.ErrPriceImpactExceeded) {
		t.Fatalf("unbounded victim behind a front-run: %v", err)
	}
	if err := victim(1); err != nil {
		t.Fatalf("bounded victim: %v", err)
	}
	e.ctx = e.ctx.WithBlockHeight(e.ctx.BlockHeight() + 1)
	if err := victim(0); err != nil {
		t.Fatalf("unbounded victim in the next block: %v", err)
	}

	// Exact-out whose max_in covers the whole input reserve is unbounded too.
	front()
	err := e.tx(func(ctx sdk.Context) error {
		_, err := e.k.SwapExactOut(ctx, ammtypes.MsgSwapExactOut{Sender: u.String(), PoolID: 1, DenomIn: "uaa", TokenOut: coin("ubb", 5_000_000), MaxIn: math.NewInt(1_000_000_000_000)})
		return err
	})
	if !errors.Is(err, ammtypes.ErrPriceImpactExceeded) {
		t.Fatalf("unbounded exact-out behind a front-run: %v", err)
	}
}

// Quotes report the impact and refuse what the handler would refuse.
func TestQuoteImpact(t *testing.T) {
	fixedGates(t)
	e, _ := impactEnv(t, ammtypes.PoolTypeConstantProduct, 1_000_000_000, 1_000_000_000, 500)
	_, _, impact, err := e.k.QuoteExactInWithImpact(e.ctx, 1, "uaa", math.NewInt(grossFor(52_000_000)))
	if err != nil || impact < 490 || impact > 500 {
		t.Fatalf("5.2%% quote: impact %d, err %v", impact, err)
	}
	if _, _, err := e.k.QuoteExactIn(e.ctx, 1, "uaa", math.NewInt(grossFor(54_000_000))); !errors.Is(err, ammtypes.ErrPriceImpactExceeded) {
		t.Fatalf("over-cap quote: %v", err)
	}
	if _, _, err := e.k.QuoteExactIn(e.ctx, 1, "ujunk", math.NewInt(1000)); !errors.Is(err, ammtypes.ErrInvalidDenoms) {
		t.Fatalf("foreign-denom quote: %v", err)
	}
}

type bigInt = big.Int

func bigFromInt(v int64) *big.Int { return big.NewInt(v) }
