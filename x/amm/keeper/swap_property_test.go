package keeper

import (
	"math/big"
	mrand "math/rand"
	"testing"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
)

// Property tests: whatever the pool state, a sequence of swaps cannot take out
// more value than it puts in, and the module account always covers the books.

type rnd struct{ *mrand.Rand }

func newRand(seed int64) rnd { return rnd{mrand.New(mrand.NewSource(seed))} }

// amount returns a positive integer with a decimal exponent drawn from
// [minExp, maxExp], spread over its magnitude.
func (r rnd) amount(minExp, maxExp int) math.Int {
	e := minExp + r.Intn(maxExp-minExp+1)
	v := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(e)), nil)
	m := new(big.Int).Rand(r.Rand, v)
	m.Add(m, big.NewInt(1))
	return math.NewIntFromBigInt(m)
}

// upTo returns a uniform integer in [1, max].
func (r rnd) upTo(max *big.Int) *big.Int {
	v := new(big.Int).Rand(r.Rand, max)
	return v.Add(v, big.NewInt(1))
}

func stablePool(ra, rb math.Int, A uint32) ammtypes.Pool {
	return ammtypes.Pool{ID: 1, Type: ammtypes.PoolTypeStableSwap, TokenA: "uaa", TokenB: "ubb",
		ReserveA: ra, ReserveB: rb, LPSupply: math.OneInt(), AmplificationCoefficient: A}
}

// minInForOut finds, by bisection on the exact-input pricing, the least input
// that buys at least dy. Nil when no input up to the bound does.
func minInForOut(p ammtypes.Pool, inIsA bool, dy *big.Int, fee uint32, bound *big.Int) *big.Int {
	ok := func(dx *big.Int) bool {
		q, err := quoteExactInV2(p, inIsA, math.NewIntFromBigInt(dx), fee)
		return err == nil && q.amountOut.Cmp(dy) >= 0
	}
	if !ok(bound) {
		return nil
	}
	lo, hi := big.NewInt(1), new(big.Int).Set(bound)
	for lo.Cmp(hi) < 0 {
		mid := new(big.Int).Add(lo, hi)
		mid.Rsh(mid, 1)
		if ok(mid) {
			hi = mid
		} else {
			lo = mid.Add(mid, big.NewInt(1))
		}
	}
	return lo
}

// Stable exact-out: the input charged always buys at least dy on the exact-in
// side (so ExactOut is never cheaper than ExactIn), and it is the bisection
// minimum or within the rounding of it.
func TestStableExactOutProperty(t *testing.T) {
	r := newRand(42)
	var over, n int
	for i := 0; i < 3000; i++ {
		ra, rb := r.amount(3, 27), r.amount(3, 27)
		A := uint32(1 + r.Intn(5000))
		fee := uint32(r.Intn(1001))
		p := stablePool(ra, rb, A)
		inIsA := r.Intn(2) == 0
		_, y := orient(p, inIsA)
		// Up to 90% of the output reserve.
		dy := new(big.Int).Rand(r.Rand, new(big.Int).Quo(new(big.Int).Mul(y, big.NewInt(9)), big.NewInt(10)))
		if dy.Sign() <= 0 {
			continue
		}
		q, err := quoteExactOutV2(p, inIsA, math.NewIntFromBigInt(dy), fee)
		if err != nil {
			continue // extreme imbalance: a clean refusal is acceptable
		}
		n++
		out := stableOutGivenD(q.x, q.y, afterFee(q.amountIn, fee), q.d, A)
		if out == nil || out.Cmp(dy) < 0 {
			t.Fatalf("pool %s/%s A=%d fee=%d: exact out charges %s for %s, exact in gives %v", ra, rb, A, fee, q.amountIn, dy, out)
		}
		bound := new(big.Int).Mul(q.amountIn, big.NewInt(2))
		if min := minInForOut(p, inIsA, dy, fee, bound); min != nil {
			if q.amountIn.Cmp(min) < 0 {
				t.Fatalf("exact out charges %s, below the exact-in minimum %s", q.amountIn, min)
			}
			if d := new(big.Int).Sub(q.amountIn, min); d.Cmp(big.NewInt(2)) > 0 {
				over++
			}
		}
	}
	if n < 1000 {
		t.Fatalf("only %d of 3000 cases quoted", n)
	}
	if over > n/100 {
		t.Fatalf("exact out overshoots the minimum by more than 2 units in %d of %d cases", over, n)
	}
}

// Swaps never shrink the pool invariant: k = x*y for constant product, D for
// StableSwap (both with the protocol share taken out of the input).
func TestInvariantNeverDecreases(t *testing.T) {
	r := newRand(9)
	checked := 0
	defer func() {
		if checked < 1500 {
			t.Fatalf("only %d of 3000 swaps priced", checked)
		}
	}()
	for i := 0; i < 3000; i++ {
		ra, rb := r.amount(4, 27), r.amount(4, 27)
		fee := uint32(1 + r.Intn(1000))
		prot := uint32(r.Intn(int(fee) + 1))
		stable := r.Intn(2) == 0
		p := makePool(1, 1)
		p.ReserveA, p.ReserveB = ra, rb
		if stable {
			p = stablePool(ra, rb, uint32(1+r.Intn(5000)))
		}
		inIsA := r.Intn(2) == 0
		var q swapQuote
		var err error
		if r.Intn(2) == 0 {
			q, err = quoteExactInV2(p, inIsA, r.amount(0, 26), fee)
		} else {
			_, y := orient(p, inIsA)
			q, err = quoteExactOutV2(p, inIsA, math.NewIntFromBigInt(r.upTo(y)), fee)
		}
		if err != nil {
			continue
		}
		checked++
		cut := protocolCut(q.amountInInt(), q.feePaidInt(), prot).BigInt()
		x2 := new(big.Int).Add(q.x, q.amountIn)
		x2.Sub(x2, cut)
		y2 := new(big.Int).Sub(q.y, q.amountOut)
		if stable {
			d2 := stableD(x2, y2, p.AmplificationCoefficient)
			// The solver converges to one unit; allow that.
			if d2 == nil || new(big.Int).Add(d2, big.NewInt(1)).Cmp(q.d) < 0 {
				t.Fatalf("D fell: %s -> %v (x %s y %s in %s out %s cut %s)", q.d, d2, q.x, q.y, q.amountIn, q.amountOut, cut)
			}
		} else {
			k1 := new(big.Int).Mul(q.x, q.y)
			k2 := new(big.Int).Mul(x2, y2)
			if k2.Cmp(k1) < 0 {
				t.Fatalf("k fell: %s -> %s", k1, k2)
			}
		}
	}
}

// Round trips through the handlers cannot extract value: sell dx, then buy it
// back by exact-in or exact-out, and the trader never ends with more of either
// token than they started with while holding no less of the other.
func TestRoundTripsExtractNothing(t *testing.T) {
	gates(t, true, true, false)
	r := newRand(11)
	done, both := 0, 0
	defer func() {
		if done < 300 || both < 150 {
			t.Fatalf("only %d of 400 first legs and %d round trips ran", done, both)
		}
	}()
	for i := 0; i < 400; i++ {
		e := newAMMEnv(t)
		typ := ammtypes.PoolTypeConstantProduct
		if i%2 == 1 {
			typ = ammtypes.PoolTypeStableSwap
		}
		ra, rb := r.amount(6, 20), r.amount(6, 20)
		e.setPool(t, 1, typ, uint32(1+r.Intn(5000)), sdk.NewCoin("uaa", ra), sdk.NewCoin("ubb", rb))
		u := addr(0x10)
		dx := math.NewIntFromBigInt(r.upTo(ra.BigInt()))
		e.bank.fund(u.String(), sdk.NewCoin("uaa", dx))
		got, err := e.k.SwapExactIn(e.ctx, ammtypes.MsgSwapExactIn{Sender: u.String(), PoolID: 1, TokenIn: sdk.NewCoin("uaa", dx), DenomOut: "ubb", MinOut: math.ZeroInt()})
		if err != nil {
			continue
		}
		done++
		var err2 error
		if r.Intn(2) == 0 {
			_, err2 = e.k.SwapExactIn(e.ctx, ammtypes.MsgSwapExactIn{Sender: u.String(), PoolID: 1, TokenIn: sdk.NewCoin("ubb", got), DenomOut: "uaa", MinOut: math.ZeroInt()})
		} else {
			_, err2 = e.k.SwapExactOut(e.ctx, ammtypes.MsgSwapExactOut{Sender: u.String(), PoolID: 1, DenomIn: "ubb", TokenOut: sdk.NewCoin("uaa", dx), MaxIn: got})
		}
		if err2 == nil {
			both++
		}
		bal := e.bank.balance(u.String())
		if bal.AmountOf("uaa").GT(dx) || (bal.AmountOf("uaa").Equal(dx) && bal.AmountOf("ubb").IsPositive()) {
			t.Fatalf("%s pool %s/%s: round trip of %s ended with %s", typ, ra, rb, dx, bal)
		}
		e.checkBooks(t)
	}
}

// A random sequence of every AMM operation, legitimate and hostile, across
// several pools: after every step the module account covers the books and LP
// balances add up to LP supply.
func TestRandomOperationSequenceKeepsBooks(t *testing.T) {
	fixedGates(t)
	for seed := int64(1); seed <= 6; seed++ {
		runOpSequence(t, seed, 400)
	}
}

// FuzzSwapSequence drives the same random operation sequence from fuzzed seeds.
func FuzzSwapSequence(f *testing.F) {
	for _, s := range []int64{1, 2, 3, 99} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, seed int64) {
		fixedGates(t)
		runOpSequence(t, seed, 150)
	})
}

func runOpSequence(t *testing.T, seed int64, steps int) {
	t.Helper()
	r := newRand(seed)
	e := newAMMEnv(t)
	e.setParams(t, func(p *ammtypes.Params) { p.MaxSwapImpactBps = uint32(r.Intn(3)) * 500 })
	denoms := []string{"uaa", "ubb", "ucc", "uqor"}
	users := []sdk.AccAddress{addr(0x21), addr(0x22), addr(0x23)}
	for _, u := range users {
		for _, d := range denoms {
			e.bank.fund(u.String(), sdk.NewCoin(d, math.NewInt(1_000_000_000_000_000)))
		}
		e.bank.fund(u.String(), sdk.NewCoin("ujunk", math.NewInt(1_000_000_000_000_000)))
	}
	e.createPool(t, users[0], coin("uaa", 1_000_000_000), coin("ubb", 3_000_000_000), ammtypes.PoolTypeConstantProduct, 0)
	e.createPool(t, users[0], coin("ubb", 2_000_000_000), coin("uqor", 2_000_000_000), ammtypes.PoolTypeStableSwap, uint32(1+r.Intn(5000)))
	e.createPool(t, users[1], coin("ucc", 5_000_000), coin("uqor", 9_000_000_000), ammtypes.PoolTypeConstantProduct, 0)
	all := append(append([]string{}, denoms...), "ujunk")
	okOps := map[int]int{}

	for i := 0; i < steps; i++ {
		u := users[r.Intn(len(users))]
		id := uint64(1 + r.Intn(3))
		p := e.pool(t, id)
		din, dout := all[r.Intn(len(all))], all[r.Intn(len(all))]
		if r.Intn(3) > 0 { // mostly well-formed pairs
			din, dout = p.TokenA, p.TokenB
			if r.Intn(2) == 0 {
				din, dout = dout, din
			}
		}
		op := r.Intn(5)
		txErr := e.tx(func(ctx sdk.Context) error {
			var err error
			switch op {
			case 0, 1:
				_, err = e.k.SwapExactIn(ctx, ammtypes.MsgSwapExactIn{Sender: u.String(), PoolID: id, TokenIn: sdk.NewCoin(din, r.amount(0, 9)), DenomOut: dout, MinOut: math.ZeroInt()})
			case 2:
				_, err = e.k.SwapExactOut(ctx, ammtypes.MsgSwapExactOut{Sender: u.String(), PoolID: id, DenomIn: din, TokenOut: sdk.NewCoin(dout, r.amount(0, 9)), MaxIn: r.amount(0, 12)})
			case 3:
				_, err = e.k.AddLiquidity(ctx, ammtypes.MsgAddLiquidity{Sender: u.String(), PoolID: id, AmountA: sdk.NewCoin(p.TokenA, r.amount(0, 9)), AmountB: sdk.NewCoin(p.TokenB, r.amount(0, 9)), MinLPOut: math.ZeroInt()})
			case 4:
				bal := e.k.GetLPBalance(ctx, id, u)
				if bal.IsPositive() {
					amt := math.NewIntFromBigInt(r.upTo(bal.BigInt()))
					_, _, err = e.k.RemoveLiquidity(ctx, ammtypes.MsgRemoveLiquidity{Sender: u.String(), PoolID: id, LPAmount: amt, MinAmountA: math.ZeroInt(), MinAmountB: math.ZeroInt()})
				}
			}
			return err
		})
		if txErr == nil {
			okOps[op]++
		}
		if err := e.booksError(); err != nil {
			t.Fatalf("seed %d step %d: %v", seed, i, err)
		}
		if i%25 == 0 {
			e.ctx = e.ctx.WithBlockHeight(e.ctx.BlockHeight() + 1)
		}
	}
	// The sequence must actually exercise the handlers, not only refusals.
	if steps >= 400 && (okOps[0]+okOps[1] < steps/10 || okOps[2] < steps/40 || okOps[3] < steps/40) {
		t.Fatalf("seed %d: too few successful operations %v", seed, okOps)
	}
	t.Logf("seed %d: successful operations by kind %v", seed, okOps)
}

// Exact-out of a few base units works whenever exact-in can buy that much: the
// one-unit precision of the solver must not turn a tiny trade into a refusal.
func TestStableExactOutSmallAmounts(t *testing.T) {
	r := newRand(21)
	for i := 0; i < 200; i++ {
		p := stablePool(r.amount(6, 24), r.amount(6, 24), uint32(1+r.Intn(5000)))
		inIsA := r.Intn(2) == 0
		for dy := int64(1); dy <= 12; dy++ {
			min := minInForOut(p, inIsA, big.NewInt(dy), 30, big.NewInt(1_000_000))
			q, err := quoteExactOutV2(p, inIsA, math.NewInt(dy), 30)
			if min == nil {
				continue // exact-in cannot buy it cheaply either (extreme price)
			}
			if err != nil {
				t.Fatalf("pool %s/%s A=%d dy=%d: exact out refused (%v), exact in buys it for %s", p.ReserveA, p.ReserveB, p.AmplificationCoefficient, dy, err, min)
			}
			if q.amountIn.Cmp(min) < 0 {
				t.Fatalf("dy=%d: exact out charges %s below the exact-in minimum %s", dy, q.amountIn, min)
			}
		}
	}
}
