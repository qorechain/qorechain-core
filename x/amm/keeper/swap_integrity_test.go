package keeper

import (
	"errors"
	"math/big"
	"testing"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
)

// ----- counter-denomination binding -----

// Cross-pool drain through SwapExactIn: pool 1 prices the trade, the payout is
// taken in pool 2's token from the shared module account. With the switch off
// the historical handler pays it (and the books stop matching the coins); with
// it on the handler refuses before any coin moves.
func TestSwapExactInForeignDenomOut(t *testing.T) {
	run := func(t *testing.T) (*ammEnv, sdk.AccAddress, error) {
		e := newAMMEnv(t)
		lp := addr(0x01)
		e.createPool(t, lp, coin("uatom", 1_000_000_000), coin("uqor", 1_000_000_000), ammtypes.PoolTypeConstantProduct, 0)
		e.createPool(t, lp, coin("uqor", 1_000_000_000), coin("uusdc", 1_000_000_000), ammtypes.PoolTypeConstantProduct, 0)
		attacker := addr(0xA1)
		e.bank.fund(attacker.String(), coin("uatom", 100_000_000))
		_, err := e.k.SwapExactIn(e.ctx, ammtypes.MsgSwapExactIn{
			Sender: attacker.String(), PoolID: 1, TokenIn: coin("uatom", 100_000_000),
			DenomOut: "uusdc", MinOut: math.ZeroInt(),
		})
		return e, attacker, err
	}

	t.Run("legacy pays the other pool's coins", func(t *testing.T) {
		legacyGates(t)
		e, attacker, err := run(t)
		if err != nil {
			t.Fatalf("historical handler refused: %v", err)
		}
		if got := e.bank.balance(attacker.String()).AmountOf("uusdc"); !got.IsPositive() {
			t.Fatalf("attacker got no uusdc (%s)", got)
		}
		if e.booksError() == nil {
			t.Fatal("expected the books to stop matching the coins held")
		}
	})
	t.Run("fixed refuses", func(t *testing.T) {
		fixedGates(t)
		e, attacker, err := run(t)
		if !errors.Is(err, ammtypes.ErrInvalidDenoms) {
			t.Fatalf("want ErrInvalidDenoms, got %v", err)
		}
		if got := e.bank.balance(attacker.String()); !got.Equal(sdk.NewCoins(coin("uatom", 100_000_000))) {
			t.Fatalf("attacker balance changed: %s", got)
		}
		e.checkBooks(t)
	})
}

// Single-pool drain through SwapExactOut: the output is real, the input is a
// worthless denomination the attacker minted.
func TestSwapExactOutJunkDenomIn(t *testing.T) {
	run := func(t *testing.T) (*ammEnv, sdk.AccAddress, error) {
		e := newAMMEnv(t)
		e.createPool(t, addr(0x01), coin("uatom", 1_000_000_000), coin("uqor", 1_000_000_000), ammtypes.PoolTypeConstantProduct, 0)
		attacker := addr(0xA2)
		e.bank.fund(attacker.String(), coin("ujunk", 1_000_000_000_000))
		_, err := e.k.SwapExactOut(e.ctx, ammtypes.MsgSwapExactOut{
			Sender: attacker.String(), PoolID: 1, DenomIn: "ujunk",
			TokenOut: coin("uqor", 100_000_000), MaxIn: math.NewInt(1_000_000_000_000),
		})
		return e, attacker, err
	}
	t.Run("legacy pays out for junk", func(t *testing.T) {
		legacyGates(t)
		e, attacker, err := run(t)
		if err != nil {
			t.Fatalf("historical handler refused: %v", err)
		}
		if got := e.bank.balance(attacker.String()).AmountOf("uqor"); !got.Equal(math.NewInt(100_000_000)) {
			t.Fatalf("attacker uqor = %s", got)
		}
	})
	t.Run("fixed refuses", func(t *testing.T) {
		fixedGates(t)
		e, _, err := run(t)
		if !errors.Is(err, ammtypes.ErrInvalidDenoms) {
			t.Fatalf("want ErrInvalidDenoms, got %v", err)
		}
		e.checkBooks(t)
	})
}

// The binding compares the ordered pair: in == out, or one side foreign, is
// refused even for callers that skip ValidateBasic (authz, adapters).
func TestPairSides(t *testing.T) {
	p := ammtypes.Pool{TokenA: "uatom", TokenB: "uqor"}
	for _, c := range []struct {
		in, out string
		ok      bool
		inIsA   bool
	}{
		{"uatom", "uqor", true, true},
		{"uqor", "uatom", true, false},
		{"uatom", "uatom", false, false},
		{"uqor", "uqor", false, false},
		{"uatom", "uusdc", false, false},
		{"ujunk", "uqor", false, false},
		{"", "uqor", false, false},
	} {
		inIsA, err := pairSides(p, c.in, c.out)
		if (err == nil) != c.ok || (c.ok && inIsA != c.inIsA) {
			t.Errorf("pairSides(%q,%q) = %v, %v", c.in, c.out, inIsA, err)
		}
	}

	fixedGates(t)
	e := newAMMEnv(t)
	e.createPool(t, addr(0x01), coin("uatom", 1_000_000_000), coin("uqor", 1_000_000_000), ammtypes.PoolTypeConstantProduct, 0)
	u := addr(0x02)
	e.bank.fund(u.String(), coin("uqor", 1_000_000))
	if _, err := e.k.SwapExactIn(e.ctx, ammtypes.MsgSwapExactIn{Sender: u.String(), PoolID: 1, TokenIn: coin("uqor", 1000), DenomOut: "uqor", MinOut: math.ZeroInt()}); !errors.Is(err, ammtypes.ErrInvalidDenoms) {
		t.Fatalf("in == out: %v", err)
	}
	if _, err := e.k.SwapExactOut(e.ctx, ammtypes.MsgSwapExactOut{Sender: u.String(), PoolID: 1, DenomIn: "uqor", TokenOut: coin("uqor", 1000), MaxIn: math.NewInt(10_000)}); !errors.Is(err, ammtypes.ErrInvalidDenoms) {
		t.Fatalf("in == out (exact out): %v", err)
	}
}

// Legitimate swaps in both directions, on both pool types, still work, and the
// module account keeps covering the books.
func TestLegitimateSwapsBothDirections(t *testing.T) {
	fixedGates(t)
	e := newAMMEnv(t)
	lp := addr(0x01)
	e.createPool(t, lp, coin("uatom", 1_000_000_000), coin("uqor", 2_000_000_000), ammtypes.PoolTypeConstantProduct, 0)
	e.createPool(t, lp, coin("uusdc", 1_000_000_000), coin("uusdt", 1_000_000_000), ammtypes.PoolTypeStableSwap, 100)
	u := addr(0x02)
	e.bank.fund(u.String(), coin("uatom", 10_000_000), coin("uqor", 10_000_000), coin("uusdc", 10_000_000), coin("uusdt", 10_000_000))
	for _, m := range []ammtypes.MsgSwapExactIn{
		{PoolID: 1, TokenIn: coin("uatom", 1_000_000), DenomOut: "uqor"},
		{PoolID: 1, TokenIn: coin("uqor", 1_000_000), DenomOut: "uatom"},
		{PoolID: 2, TokenIn: coin("uusdc", 1_000_000), DenomOut: "uusdt"},
		{PoolID: 2, TokenIn: coin("uusdt", 1_000_000), DenomOut: "uusdc"},
	} {
		m.Sender, m.MinOut = u.String(), math.OneInt()
		if _, err := e.k.SwapExactIn(e.ctx, m); err != nil {
			t.Fatalf("exact in %s -> %s: %v", m.TokenIn.Denom, m.DenomOut, err)
		}
		e.checkBooks(t)
	}
	for _, m := range []ammtypes.MsgSwapExactOut{
		{PoolID: 1, DenomIn: "uatom", TokenOut: coin("uqor", 500_000)},
		{PoolID: 1, DenomIn: "uqor", TokenOut: coin("uatom", 500_000)},
		{PoolID: 2, DenomIn: "uusdc", TokenOut: coin("uusdt", 500_000)},
		{PoolID: 2, DenomIn: "uusdt", TokenOut: coin("uusdc", 500_000)},
	} {
		m.Sender, m.MaxIn = u.String(), math.NewInt(5_000_000)
		if _, err := e.k.SwapExactOut(e.ctx, m); err != nil {
			t.Fatalf("exact out %s -> %s: %v", m.DenomIn, m.TokenOut.Denom, err)
		}
		e.checkBooks(t)
	}
}

// ----- StableSwap exact-output -----

// The historical case: exact-in on the stable curve imbalances the pool, then
// exact-out, which the historical handler prices on the constant-product
// inverse, buys the abundant token back at the reserve ratio.
func TestStableExactOutRoundTrip(t *testing.T) {
	run := func(t *testing.T) (start, end math.Int) {
		e := newAMMEnv(t)
		e.setPool(t, 1, ammtypes.PoolTypeStableSwap, 100, coin("uusdc", 100_000_000_000), coin("uusdt", 100_000_000_000))
		a := addr(0xA3)
		e.bank.fund(a.String(), coin("uusdc", 60_000_000_000))
		start = math.NewInt(60_000_000_000)
		got, err := e.k.SwapExactIn(e.ctx, ammtypes.MsgSwapExactIn{Sender: a.String(), PoolID: 1, TokenIn: coin("uusdc", 60_000_000_000), DenomOut: "uusdt", MinOut: math.ZeroInt()})
		if err != nil {
			t.Fatal(err)
		}
		// Buy back as much uusdc as possible for the uusdt received.
		held := e.bank.balance(a.String()).AmountOf("uusdt")
		lo, hi := int64(1), int64(99_000_000_000)
		for lo < hi {
			mid := (lo + hi + 1) / 2
			p := e.pool(t, 1)
			var in math.Int
			var qerr error
			if swapIntegrityOn(e.ctx) {
				var q swapQuote
				q, qerr = quoteExactOutV2(p, false, math.NewInt(mid), e.k.GetParams(e.ctx).SwapFeeBps)
				if qerr == nil {
					in = q.amountInInt()
				}
			} else {
				in, _, qerr = computeCPSwapIn(p, "uusdc", math.NewInt(mid), e.k.GetParams(e.ctx).SwapFeeBps)
			}
			if qerr == nil && in.LTE(held) {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		if _, err := e.k.SwapExactOut(e.ctx, ammtypes.MsgSwapExactOut{Sender: a.String(), PoolID: 1, DenomIn: "uusdt", TokenOut: coin("uusdc", lo), MaxIn: held}); err != nil {
			t.Fatalf("exact out %d: %v", lo, err)
		}
		_ = got
		bal := e.bank.balance(a.String())
		e.checkBooks(t)
		return start, bal.AmountOf("uusdc").Add(bal.AmountOf("uusdt"))
	}
	t.Run("legacy round trip gains", func(t *testing.T) {
		legacyGates(t)
		start, end := run(t)
		if !end.GT(start) {
			t.Fatalf("expected the historical pricing to pay out more than it took: %s -> %s", start, end)
		}
		t.Logf("legacy: %s -> %s (gain %s)", start, end, end.Sub(start))
	})
	t.Run("fixed round trip loses the fee", func(t *testing.T) {
		gates(t, true, true, false)
		start, end := run(t)
		if !end.LT(start) {
			t.Fatalf("round trip should cost the trader: %s -> %s", start, end)
		}
		t.Logf("fixed: %s -> %s (loss %s)", start, end, start.Sub(end))
	})
}

// Below the switch QuoteExactOut refuses StableSwap pools as it always did;
// from it the quote matches what the handler charges.
func TestQuoteExactOutStable(t *testing.T) {
	quote := func(t *testing.T) (*ammEnv, math.Int, error) {
		e := newAMMEnv(t)
		e.setPool(t, 1, ammtypes.PoolTypeStableSwap, 200, coin("uusdc", 5_000_000_000), coin("uusdt", 7_000_000_000))
		in, _, err := e.k.QuoteExactOut(e.ctx, 1, "uusdt", math.NewInt(1_000_000_000))
		return e, in, err
	}
	t.Run("legacy", func(t *testing.T) {
		legacyGates(t)
		if _, _, err := quote(t); !errors.Is(err, ammtypes.ErrNotImplemented) {
			t.Fatalf("want ErrNotImplemented, got %v", err)
		}
	})
	t.Run("fixed", func(t *testing.T) {
		gates(t, true, true, false)
		e, in, err := quote(t)
		if err != nil {
			t.Fatal(err)
		}
		u := addr(0x05)
		e.bank.fund(u.String(), coin("uusdc", 2_000_000_000))
		charged, err := e.k.SwapExactOut(e.ctx, ammtypes.MsgSwapExactOut{Sender: u.String(), PoolID: 1, DenomIn: "uusdc", TokenOut: coin("uusdt", 1_000_000_000), MaxIn: math.NewInt(2_000_000_000)})
		if err != nil {
			t.Fatal(err)
		}
		if !charged.Equal(in) {
			t.Fatalf("quote %s, charged %s", in, charged)
		}
	})
}

// Stable exact-out charges a fixed gas per Newton solve from the switch on.
func TestStableSolveGasCharged(t *testing.T) {
	fixedGates(t)
	e := newAMMEnv(t)
	e.setPool(t, 1, ammtypes.PoolTypeStableSwap, 100, coin("uusdc", 1_000_000_000), coin("uusdt", 1_000_000_000))
	u := addr(0x06)
	e.bank.fund(u.String(), coin("uusdc", 10_000_000))
	before := e.ctx.GasMeter().GasConsumed()
	if _, err := e.k.SwapExactIn(e.ctx, ammtypes.MsgSwapExactIn{Sender: u.String(), PoolID: 1, TokenIn: coin("uusdc", 1_000_000), DenomOut: "uusdt", MinOut: math.OneInt()}); err != nil {
		t.Fatal(err)
	}
	if used := e.ctx.GasMeter().GasConsumed() - before; used < 2*StableSwapSolveGas {
		t.Fatalf("stable exact-in used %d gas, want at least %d for two solves", used, 2*StableSwapSolveGas)
	}
}

// ----- overflow safety -----

// 18-decimal reserves around 1e27 per side made the historical solver panic
// in math.Int (D^3 > 2^256). The fixed path quotes them.
func TestStableLargeReservesNoPanic(t *testing.T) {
	big27 := "1000000000000000000000000000"
	p := ammtypes.Pool{ID: 1, Type: ammtypes.PoolTypeStableSwap, TokenA: "aeth", TokenB: "aweth",
		ReserveA: bigCoin("aeth", big27).Amount, ReserveB: bigCoin("aweth", big27).Amount,
		LPSupply: math.OneInt(), AmplificationCoefficient: 100}
	dx := bigCoin("aeth", "1000000000000000000000").Amount

	func() {
		defer func() {
			if recover() == nil {
				t.Error("historical solver no longer panics at 1e27; the regression pin is stale")
			}
		}()
		_, _, _ = computeStableSwapOut(p, "aeth", dx, 30)
	}()

	q, err := quoteExactInV2(p, true, dx, 30)
	if err != nil {
		t.Fatalf("exact in at 1e27: %v", err)
	}
	if q.amountOut.Cmp(dx.BigInt()) >= 0 || q.amountOut.Sign() <= 0 {
		t.Fatalf("exact in at 1e27 gave %s for %s", q.amountOut, dx)
	}
	q2, err := quoteExactOutV2(p, true, q.amountOutInt(), 30)
	if err != nil {
		t.Fatalf("exact out at 1e27: %v", err)
	}
	if q2.amountIn.Cmp(dx.BigInt()) > 0 {
		t.Fatalf("exact out charges %s, exact in bought the same for %s", q2.amountIn, dx)
	}
}

// A pool grown beyond 2^128 per side (AddLiquidity has no cap) and even close to
// the 256-bit bound answers with a clean error or a quote, never a panic, in
// both directions and in both quotes.
func TestHugeReservesCleanErrors(t *testing.T) {
	fixedGates(t)
	for _, exp := range []uint{130, 200, 250, 255} {
		r := new(big.Int).Lsh(big.NewInt(1), exp)
		for _, typ := range []ammtypes.PoolType{ammtypes.PoolTypeStableSwap, ammtypes.PoolTypeConstantProduct} {
			e := newAMMEnv(t)
			e.setPool(t, 1, typ, 100, sdk.NewCoin("uaa", math.NewIntFromBigInt(r)), sdk.NewCoin("ubb", math.NewIntFromBigInt(r)))
			u := addr(0x07)
			amt := math.NewIntFromBigInt(new(big.Int).Rsh(r, 4))
			e.bank.fund(u.String(), sdk.NewCoin("uaa", amt), sdk.NewCoin("ubb", amt))
			func() {
				defer func() {
					if v := recover(); v != nil {
						t.Fatalf("2^%d %s panicked: %v", exp, typ, v)
					}
				}()
				_, _ = e.k.SwapExactIn(e.ctx, ammtypes.MsgSwapExactIn{Sender: u.String(), PoolID: 1, TokenIn: sdk.NewCoin("uaa", amt), DenomOut: "ubb", MinOut: math.ZeroInt()})
				_, _ = e.k.SwapExactOut(e.ctx, ammtypes.MsgSwapExactOut{Sender: u.String(), PoolID: 1, DenomIn: "ubb", TokenOut: sdk.NewCoin("uaa", math.NewIntFromBigInt(new(big.Int).Rsh(r, 6))), MaxIn: amt})
				_, _, _ = e.k.QuoteExactIn(e.ctx, 1, "uaa", amt)
				_, _, _ = e.k.QuoteExactOut(e.ctx, 1, "ubb", amt)
			}()
			e.checkBooks(t)
		}
	}
}

// ----- constant product is unchanged -----

// The v3.2.2 constant-product pricing gives the historical numbers wherever the
// historical math did not overflow.
func TestCPV2MatchesLegacy(t *testing.T) {
	r := newRand(7)
	for i := 0; i < 5000; i++ {
		ra, rb := r.amount(3, 24), r.amount(3, 24)
		p := makePool(1, 1)
		p.ReserveA, p.ReserveB = ra, rb
		fee := uint32(r.Intn(1001))
		dx := r.amount(0, 22)
		want, wantFee, werr := computeCPSwapOut(p, "uatom", dx, fee)
		q, gerr := quoteExactInV2(p, true, dx, fee)
		if (werr == nil) != (gerr == nil) {
			t.Fatalf("exact in %s/%s dx=%s fee=%d: legacy err %v, v2 err %v", ra, rb, dx, fee, werr, gerr)
		}
		if werr == nil && (!want.Equal(q.amountOutInt()) || !wantFee.Equal(q.feePaidInt())) {
			t.Fatalf("exact in mismatch: legacy %s/%s, v2 %s/%s", want, wantFee, q.amountOut, q.feePaid)
		}
		dy := r.amount(0, 22)
		wantIn, wantInFee, werr := computeCPSwapIn(p, "uusdc", dy, fee)
		q2, gerr := quoteExactOutV2(p, true, dy, fee)
		if (werr == nil) != (gerr == nil) {
			t.Fatalf("exact out: legacy err %v, v2 err %v", werr, gerr)
		}
		if werr == nil && (!wantIn.Equal(q2.amountInInt()) || !wantInFee.Equal(q2.feePaidInt())) {
			t.Fatalf("exact out mismatch: legacy %s/%s, v2 %s/%s", wantIn, wantInFee, q2.amountIn, q2.feePaid)
		}
	}
}

// A stable swap that fails after its Newton solves still pays for them: a
// two-unit input solves D and the output side, then finds nothing to pay out.
// The pricing reports the solves with the error, and the handler charges
// exactly that much more than the same failure on a constant-product pool.
func TestStableSolveGasChargedOnFailure(t *testing.T) {
	fixedGates(t)
	p := ammtypes.Pool{ID: 1, Type: ammtypes.PoolTypeStableSwap, TokenA: "uusdc", TokenB: "uusdt",
		ReserveA: math.NewInt(1_000_000_000), ReserveB: math.NewInt(1_000_000_000),
		LPSupply: math.OneInt(), AmplificationCoefficient: 100}
	q, err := quoteExactInV2(p, true, math.NewInt(2), 30)
	if !errors.Is(err, ammtypes.ErrInsufficientLiquidity) {
		t.Fatalf("got %v, want ErrInsufficientLiquidity", err)
	}
	if q.solves != 2 {
		t.Fatalf("failed quote reported %d solves, want 2", q.solves)
	}

	e := newAMMEnv(t)
	e.setPool(t, 1, ammtypes.PoolTypeStableSwap, 100, coin("uusdc", 1_000_000_000), coin("uusdt", 1_000_000_000))
	u := addr(0x07)
	e.bank.fund(u.String(), coin("uusdc", 10))
	before := e.ctx.GasMeter().GasConsumed()
	_, err = e.k.SwapExactIn(e.ctx, ammtypes.MsgSwapExactIn{Sender: u.String(), PoolID: 1, TokenIn: coin("uusdc", 2), DenomOut: "uusdt", MinOut: math.ZeroInt()})
	if !errors.Is(err, ammtypes.ErrInsufficientLiquidity) {
		t.Fatalf("got %v, want ErrInsufficientLiquidity", err)
	}
	stableUsed := e.ctx.GasMeter().GasConsumed() - before

	e2 := newAMMEnv(t)
	e2.setPool(t, 1, ammtypes.PoolTypeConstantProduct, 0, coin("uusdc", 1_000_000_000), coin("uusdt", 1_000_000_000))
	e2.bank.fund(u.String(), coin("uusdc", 10))
	before = e2.ctx.GasMeter().GasConsumed()
	_, err = e2.k.SwapExactIn(e2.ctx, ammtypes.MsgSwapExactIn{Sender: u.String(), PoolID: 1, TokenIn: coin("uusdc", 2), DenomOut: "uusdt", MinOut: math.ZeroInt()})
	if !errors.Is(err, ammtypes.ErrInsufficientLiquidity) {
		t.Fatalf("constant product: got %v, want ErrInsufficientLiquidity", err)
	}
	cpUsed := e2.ctx.GasMeter().GasConsumed() - before
	if stableUsed < cpUsed+2*StableSwapSolveGas {
		t.Fatalf("failed stable exact-in used %d gas, constant product %d; want at least %d more for two solves",
			stableUsed, cpUsed, 2*StableSwapSolveGas)
	}
}
