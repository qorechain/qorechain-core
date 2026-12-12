// Swap pricing from the v3.2.2 plan height (amm-swap-integrity).
//
// Differences from the historical functions in cp_math.go / stable_swap.go,
// which stay untouched for replay:
//
//   - Every intermediate is a math/big integer, so no product can overflow
//     and panic. The historical StableSwap solver computed D^3 in 256-bit
//     math.Int and panicked for D above ~4.9e25 (about 2.4e7 whole tokens per
//     side for an 18-decimal asset); here a result that does not fit a 256-bit
//     amount is a clean error instead.
//   - StableSwap has a real inverse (exact output), solved on the same
//     invariant and checked against the exact-input direction, so an
//     exact-output swap never costs less than the exact-input swap that yields
//     the same output. The historical handler priced StableSwap exact-output
//     with the constant-product inverse.
//   - StableSwap exact-input rounds its output one base unit in the pool's
//     favour (dy = y - yNew - 1), as Curve does, because the Newton solve is
//     only exact to one unit.
//
// Constant-product results are identical to the historical ones whenever the
// historical math did not overflow.
package keeper

import (
	"math/big"

	"cosmossdk.io/math"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
)

const (
	bps = 10000

	// stableGuardSteps bounds the exact-output verification loop. A randomised
	// replica of the solver (A 1..5000, reserves 1e3..9e27, extreme
	// imbalance) never needed a step; the bound is a determinism guard.
	stableGuardSteps = 8

	// StableSwapSolveGas is charged for every Newton solve a StableSwap swap
	// or quote runs on the v3.2.2 path. The solver is up to 64 iterations of
	// wide integer arithmetic that the store gas does not see.
	StableSwapSolveGas uint64 = 2500
)

var bigBps = big.NewInt(bps)

// pairSides binds a swap's two denominations to the pool. It accepts exactly
// (TokenA -> TokenB) or (TokenB -> TokenA) and reports which side the input
// is. Anything else, including a denomination the pool does not hold on
// either side, is ErrInvalidDenoms: the pool is the only authority on which
// two coins a swap on it may move.
func pairSides(p ammtypes.Pool, denomIn, denomOut string) (inIsA bool, err error) {
	switch {
	case denomIn == p.TokenA && denomOut == p.TokenB:
		return true, nil
	case denomIn == p.TokenB && denomOut == p.TokenA:
		return false, nil
	default:
		return false, ammtypes.ErrInvalidDenoms
	}
}

// counterDenom returns the pool's other denomination for a quote that names
// only one side.
func counterDenom(p ammtypes.Pool, denom string) (string, error) {
	switch denom {
	case p.TokenA:
		return p.TokenB, nil
	case p.TokenB:
		return p.TokenA, nil
	default:
		return "", ammtypes.ErrInvalidDenoms
	}
}

// swapQuote is one priced swap on the v3.2.2 path. On an error the pricing
// functions still return the Newton solves they ran (solves only), so a swap
// that fails after solving pays for them like one that succeeds.
type swapQuote struct {
	amountIn  *big.Int // gross input, fee included
	amountOut *big.Int
	dxAfter   *big.Int // input that moves the curve: amountIn minus the fee
	feePaid   *big.Int // amountIn - dxAfter
	solves    int      // Newton solves run (StableSwap), charged as gas
	x, y      *big.Int // pre-trade reserves on the input and output side
	d         *big.Int // StableSwap invariant at (x, y); nil for constant product
}

func (q swapQuote) amountInInt() math.Int  { return math.NewIntFromBigInt(q.amountIn) }
func (q swapQuote) amountOutInt() math.Int { return math.NewIntFromBigInt(q.amountOut) }
func (q swapQuote) feePaidInt() math.Int   { return math.NewIntFromBigInt(q.feePaid) }

// fitsAmount reports whether b is a valid coin amount (non-negative, 256 bits).
func fitsAmount(b *big.Int) bool { return b.Sign() >= 0 && b.BitLen() <= math.MaxBitLen }

func orient(p ammtypes.Pool, inIsA bool) (x, y *big.Int) {
	if inIsA {
		return p.ReserveA.BigInt(), p.ReserveB.BigInt()
	}
	return p.ReserveB.BigInt(), p.ReserveA.BigInt()
}

// afterFee returns floor(dx * (10000 - feeBps) / 10000).
func afterFee(dx *big.Int, feeBps uint32) *big.Int {
	r := new(big.Int).Mul(dx, big.NewInt(int64(bps)-int64(feeBps)))
	return r.Quo(r, bigBps)
}

// ceilQuo returns ceil(a / b) for a >= 0, b > 0.
func ceilQuo(a, b *big.Int) *big.Int {
	q, m := new(big.Int).QuoRem(a, b, new(big.Int))
	if m.Sign() != 0 {
		q.Add(q, big.NewInt(1))
	}
	return q
}

// grossForAfterFee returns the smallest-by-formula gross input whose after-fee
// part is at least dxAfter: ceil(dxAfter * 10000 / (10000 - feeBps)).
func grossForAfterFee(dxAfter *big.Int, feeBps uint32) *big.Int {
	return ceilQuo(new(big.Int).Mul(dxAfter, bigBps), big.NewInt(int64(bps)-int64(feeBps)))
}

func reservesUsable(p ammtypes.Pool) bool {
	return !p.ReserveA.IsNil() && !p.ReserveB.IsNil() && p.ReserveA.IsPositive() && p.ReserveB.IsPositive()
}

// quoteExactInV2 prices a fixed-input swap of dx on the input side.
func quoteExactInV2(p ammtypes.Pool, inIsA bool, dx math.Int, feeBps uint32) (swapQuote, error) {
	if dx.IsNil() || !dx.IsPositive() {
		return swapQuote{}, ammtypes.ErrInvalidAmount
	}
	if !reservesUsable(p) {
		return swapQuote{}, ammtypes.ErrInsufficientLiquidity
	}
	x, y := orient(p, inIsA)
	q := swapQuote{amountIn: dx.BigInt(), x: x, y: y}
	q.dxAfter = afterFee(q.amountIn, feeBps)
	if q.dxAfter.Sign() <= 0 {
		return swapQuote{}, ammtypes.ErrInvalidAmount
	}
	q.feePaid = new(big.Int).Sub(q.amountIn, q.dxAfter)

	switch p.Type {
	case ammtypes.PoolTypeConstantProduct:
		// dy = y * dxAfter / (x + dxAfter)
		num := new(big.Int).Mul(y, q.dxAfter)
		q.amountOut = num.Quo(num, new(big.Int).Add(x, q.dxAfter))
	case ammtypes.PoolTypeStableSwap:
		if p.AmplificationCoefficient < 1 {
			return swapQuote{}, ammtypes.ErrInvalidPool
		}
		q.d = stableD(x, y, p.AmplificationCoefficient)
		q.solves++
		if q.d == nil {
			return swapQuote{solves: q.solves}, ammtypes.ErrInvalidPool
		}
		q.amountOut = stableOutGivenD(x, y, q.dxAfter, q.d, p.AmplificationCoefficient)
		q.solves++
	default:
		return swapQuote{}, ammtypes.ErrInvalidPoolType
	}
	if q.amountOut == nil || q.amountOut.Sign() <= 0 || q.amountOut.Cmp(y) >= 0 {
		return swapQuote{solves: q.solves}, ammtypes.ErrInsufficientLiquidity
	}
	return q, nil
}

// quoteExactOutV2 prices a fixed-output swap of dy on the output side.
func quoteExactOutV2(p ammtypes.Pool, inIsA bool, dy math.Int, feeBps uint32) (swapQuote, error) {
	if dy.IsNil() || !dy.IsPositive() {
		return swapQuote{}, ammtypes.ErrInvalidAmount
	}
	if !reservesUsable(p) {
		return swapQuote{}, ammtypes.ErrInsufficientLiquidity
	}
	x, y := orient(p, inIsA)
	q := swapQuote{amountOut: dy.BigInt(), x: x, y: y}
	if q.amountOut.Cmp(y) >= 0 {
		return swapQuote{}, ammtypes.ErrInsufficientLiquidity
	}

	switch p.Type {
	case ammtypes.PoolTypeConstantProduct:
		// dxAfter = ceil(x * dy / (y - dy)); dx = ceil(dxAfter * 10000 / (10000 - fee)).
		// The fee reported is dx - dxAfter, as the historical quote reported it.
		q.dxAfter = ceilQuo(new(big.Int).Mul(x, q.amountOut), new(big.Int).Sub(y, q.amountOut))
		q.amountIn = grossForAfterFee(q.dxAfter, feeBps)
		q.feePaid = new(big.Int).Sub(q.amountIn, q.dxAfter)
	case ammtypes.PoolTypeStableSwap:
		A := p.AmplificationCoefficient
		if A < 1 {
			return swapQuote{}, ammtypes.ErrInvalidPool
		}
		q.d = stableD(x, y, A)
		q.solves++
		if q.d == nil {
			return swapQuote{solves: q.solves}, ammtypes.ErrInvalidPool
		}
		// The invariant is symmetric in its two coordinates, so the same solver
		// gives the input-side reserve that keeps D with y - dy on the output
		// side.
		xNew := stableY(new(big.Int).Sub(y, q.amountOut), q.d, A)
		q.solves++
		if xNew == nil {
			return swapQuote{solves: q.solves}, ammtypes.ErrInsufficientLiquidity
		}
		// The solve is exact to one unit, so for a one-unit output it can land
		// on x itself. The estimate only seeds the verification below, which is
		// what guarantees the price; start it at one unit rather than refuse.
		dxAfter := new(big.Int).Sub(xNew, x)
		if dxAfter.Sign() < 0 {
			dxAfter.SetInt64(0)
		}
		dxAfter.Add(dxAfter, big.NewInt(1))
		dx := grossForAfterFee(dxAfter, feeBps)
		// Verify against the exact-input direction on the same D: the input
		// charged must buy at least dy there too, so a round trip can never
		// return more than it cost.
		for step := 0; ; step++ {
			out := stableOutGivenD(x, y, afterFee(dx, feeBps), q.d, A)
			q.solves++
			if out != nil && out.Cmp(q.amountOut) >= 0 {
				break
			}
			if step == stableGuardSteps {
				return swapQuote{solves: q.solves}, ammtypes.ErrInsufficientLiquidity
			}
			dx.Add(dx, big.NewInt(1))
		}
		q.amountIn = dx
		q.dxAfter = afterFee(dx, feeBps)
		q.feePaid = new(big.Int).Sub(dx, q.dxAfter)
	default:
		return swapQuote{}, ammtypes.ErrInvalidPoolType
	}
	if !fitsAmount(q.amountIn) {
		return swapQuote{solves: q.solves}, ammtypes.ErrInvalidAmount
	}
	return q, nil
}

// ----- StableSwap solver (n = 2), unbounded integers -----
//
// Invariant: 4A(x+y) + D = 4AD + D^3 / (4xy). Same Newton iterations as the
// historical solver, same 64-step bound, same |next - D| <= 1 stop.

// stableD solves the invariant D for reserves (x, y). Nil when degenerate or
// when D does not fit a 256-bit amount.
func stableD(x, y *big.Int, A uint32) *big.Int {
	if x.Sign() <= 0 || y.Sign() <= 0 || A == 0 {
		return nil
	}
	a4 := new(big.Int).Mul(big.NewInt(4), big.NewInt(int64(A)))
	s := new(big.Int).Add(x, y)
	xy4 := new(big.Int).Mul(x, y)
	xy4.Mul(xy4, big.NewInt(4))
	a4s := new(big.Int).Mul(a4, s)
	a4m1 := new(big.Int).Sub(a4, big.NewInt(1))

	D := new(big.Int).Set(s)
	for i := 0; i < stableSwapMaxIterations; i++ {
		// Dp = D^3 / (4xy)
		Dp := new(big.Int).Mul(D, D)
		Dp.Mul(Dp, D)
		Dp.Quo(Dp, xy4)
		// next = (4A*s + 2*Dp) * D / ((4A - 1) * D + 3 * Dp)
		num := new(big.Int).Lsh(Dp, 1)
		num.Add(num, a4s)
		num.Mul(num, D)
		den := new(big.Int).Mul(a4m1, D)
		den.Add(den, new(big.Int).Mul(big.NewInt(3), Dp))
		if den.Sign() <= 0 {
			return nil
		}
		next := num.Quo(num, den)
		diff := new(big.Int).Sub(next, D)
		D = next
		if diff.CmpAbs(big.NewInt(1)) <= 0 {
			break
		}
	}
	if D.Sign() <= 0 || !fitsAmount(D) {
		return nil
	}
	return D
}

// stableY solves the other reserve given one reserve x and the invariant D:
// y^2 + (b - D) y = c with b = x + D/(4A), c = D^3 / (16 A x). Nil when
// degenerate.
func stableY(x, D *big.Int, A uint32) *big.Int {
	if x.Sign() <= 0 || D.Sign() <= 0 || A == 0 {
		return nil
	}
	a := big.NewInt(int64(A))
	c := new(big.Int).Mul(D, D)
	c.Mul(c, D)
	c.Quo(c, new(big.Int).Mul(new(big.Int).Mul(big.NewInt(16), a), x))
	b := new(big.Int).Quo(D, new(big.Int).Mul(big.NewInt(4), a))
	b.Add(b, x)
	bMinusD := new(big.Int).Sub(b, D)

	y := new(big.Int).Set(D)
	for i := 0; i < stableSwapMaxIterations; i++ {
		num := new(big.Int).Mul(y, y)
		num.Add(num, c)
		den := new(big.Int).Lsh(y, 1)
		den.Add(den, bMinusD)
		if den.Sign() <= 0 {
			return nil
		}
		next := num.Quo(num, den)
		diff := new(big.Int).Sub(next, y)
		y = next
		if diff.CmpAbs(big.NewInt(1)) <= 0 {
			break
		}
	}
	if y.Sign() <= 0 {
		return nil
	}
	return y
}

// stableOutGivenD is the exact-input output for dxAfter on the input side,
// with the pool-favouring one-unit rounding. Nil when the pool cannot pay.
func stableOutGivenD(x, y, dxAfter, D *big.Int, A uint32) *big.Int {
	yNew := stableY(new(big.Int).Add(x, dxAfter), D, A)
	if yNew == nil || yNew.Cmp(y) >= 0 {
		return nil
	}
	dy := new(big.Int).Sub(y, yNew)
	dy.Sub(dy, big.NewInt(1))
	if dy.Sign() <= 0 {
		return nil
	}
	return dy
}

// ----- Price impact -----

// marginalPrice returns the pre-trade marginal price of the input in output
// units as a fraction num/den, on the curve the pool actually trades on.
//
//	constant product: y / x
//	StableSwap:       -dy/dx of the invariant
//	                  = (16A x^2 y^2 + D^3 y) / (16A x^2 y^2 + D^3 x)
func marginalPrice(p ammtypes.Pool, x, y, D *big.Int) (num, den *big.Int) {
	if p.Type != ammtypes.PoolTypeStableSwap || D == nil {
		return new(big.Int).Set(y), new(big.Int).Set(x)
	}
	xy := new(big.Int).Mul(x, y)
	t := new(big.Int).Mul(xy, xy)
	t.Mul(t, big.NewInt(16*int64(p.AmplificationCoefficient)))
	d3 := new(big.Int).Mul(D, D)
	d3.Mul(d3, D)
	num = new(big.Int).Add(t, new(big.Int).Mul(d3, y))
	den = new(big.Int).Add(t, new(big.Int).Mul(d3, x))
	return num, den
}

// withinImpactCap reports whether receiving dy for dxAfter is no worse than
// the reference price num/den by more than capBps. tol base units of output
// rounding are forgiven, so small trades and pools pairing very different
// decimals are not refused for the floor in the output alone:
//
//	(dy + tol) * den * 10000 >= dxAfter * num * (10000 - capBps)
func withinImpactCap(num, den, dxAfter, dy *big.Int, tol int64, capBps uint32) bool {
	lhs := new(big.Int).Add(dy, big.NewInt(tol))
	lhs.Mul(lhs, den)
	lhs.Mul(lhs, bigBps)
	rhs := new(big.Int).Mul(dxAfter, num)
	rhs.Mul(rhs, big.NewInt(int64(bps)-int64(capBps)))
	return lhs.Cmp(rhs) >= 0
}

// impactBps is how far the execution price dy/dxAfter falls below the
// reference price num/den, in basis points (0 when it does not).
func impactBps(num, den, dxAfter, dy *big.Int) uint32 {
	if dxAfter.Sign() <= 0 || num.Sign() <= 0 {
		return 0
	}
	ratio := new(big.Int).Mul(dy, den)
	ratio.Mul(ratio, bigBps)
	ratio.Quo(ratio, new(big.Int).Mul(dxAfter, num))
	if ratio.Cmp(bigBps) >= 0 {
		return 0
	}
	return uint32(bps - ratio.Int64())
}

// impactTolerance is the output rounding forgiven by the impact check: one
// unit for constant product (the floor), two for StableSwap (the floor plus
// the solver's one-unit precision and the pool-favouring rounding).
func impactTolerance(p ammtypes.Pool) int64 {
	if p.Type == ammtypes.PoolTypeStableSwap {
		return 2
	}
	return 1
}
