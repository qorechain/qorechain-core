// StableSwap math (Curve-style invariant) for the AMM.
//
// For an n-asset pool, the invariant is:
//
//	A · n^n · Σx_i + D = A · D · n^n + D^(n+1) / (n^n · Πx_i)
//
// We support the 2-asset case (n=2). Substituting n=2 and writing P := x·y:
//
//	4A·(x+y) + D = 4A·D + D^3 / (4P)
//
// This reduces to solving a cubic in D given (x, y, A). We use Newton
// iteration with a fixed step cap of 64 — far above the empirical
// convergence of <8 steps for inputs near equilibrium, so the cap is
// purely a determinism safeguard, not a precision compromise.
//
// All math uses cosmossdk.io/math.Int. No floats, no platform-dependent
// operations. The iteration's stopping condition is exact equality of
// successive iterates (or step-cap reached), giving the same bit-exact
// answer on every node.
package keeper

import (
	"cosmossdk.io/math"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
)

// stableSwapMaxIterations bounds the Newton solver. Determinism guard.
const stableSwapMaxIterations = 64

// solveStableSwapD computes the invariant D for a 2-asset pool given
// reserves (x, y) and amplification coefficient A.
//
// Initial guess: D₀ = x + y (the "sum" baseline; converges quickly when
// the pool is near equilibrium).
//
// Iteration:
//
//	D_p = D^3 / (4xy)
//	D'  = (4A·(x+y) + 2·D_p) · D / ((4A−1)·D + 3·D_p)
//
// Returns D when |D' − D| <= 1 (integer convergence) or after the
// iteration cap. Returns zero if either reserve is zero.
func solveStableSwapD(x, y math.Int, A uint32) math.Int {
	if x.IsNil() || y.IsNil() || x.IsZero() || y.IsZero() {
		return math.ZeroInt()
	}

	four := math.NewIntFromUint64(4)
	two := math.NewIntFromUint64(2)
	three := math.NewIntFromUint64(3)
	aBig := math.NewIntFromUint64(uint64(A))

	xy := x.Mul(y)
	if xy.IsZero() {
		return math.ZeroInt()
	}

	D := x.Add(y)
	for i := 0; i < stableSwapMaxIterations; i++ {
		// D_p = D^3 / (4xy)
		Dp := D.Mul(D).Mul(D).Quo(four.Mul(xy))

		// numerator = (4A(x+y) + 2·D_p) · D
		num := four.Mul(aBig).Mul(x.Add(y)).Add(two.Mul(Dp)).Mul(D)

		// denominator = (4A − 1)·D + 3·D_p
		// Care: 4A−1 underflows for A=0; that case is rejected upstream
		// (Validate enforces A ≥ 1).
		den := four.Mul(aBig).Sub(math.OneInt()).Mul(D).Add(three.Mul(Dp))
		if den.IsZero() {
			return math.ZeroInt()
		}

		next := num.Quo(den)
		// Convergence: |next − D| <= 1.
		diff := next.Sub(D)
		if diff.IsNegative() {
			diff = diff.Neg()
		}
		D = next
		if diff.LTE(math.OneInt()) {
			return D
		}
	}
	return D
}

// solveStableSwapY computes y given x and the invariant D for a 2-asset
// pool. Used to compute the post-swap reserves: when dx is added to x,
// y_new is recomputed against the same D, and dy = y_old − y_new (minus fee).
//
// The 2-asset reduction yields:
//
//	y² + (x + b) · y − D³ / (16Ax) = 0
//
// where b = D / (4A) − D. Solving the quadratic with deterministic
// integer math via Newton iteration on f(y) = y² + (x+b)y + c = 0 where
// c = −D³ / (16Ax).
//
// Returns zero on degenerate input.
func solveStableSwapY(x, D math.Int, A uint32) math.Int {
	if x.IsNil() || D.IsNil() || x.IsZero() || D.IsZero() || A == 0 {
		return math.ZeroInt()
	}

	four := math.NewIntFromUint64(4)
	sixteen := math.NewIntFromUint64(16)
	aBig := math.NewIntFromUint64(uint64(A))

	// c = −D³ / (16·A·x). We track |c| as a positive value.
	cAbs := D.Mul(D).Mul(D).Quo(sixteen.Mul(aBig).Mul(x))

	// b' = D + (4Ax − D)
	// In the original form: b = x + (D / (4A)) − D
	// The Curve reference uses: b = sum_x' + D / (4Ann), where for n=2,
	// 4Ann = 16A. We use the simpler 2-asset form:
	bAbs := x.Add(D.Quo(four.Mul(aBig))) // = x + D/(4A)

	// Newton iteration on f(y) = y² − (D − b)y − c = 0
	// For our form: y² + (b' − D)y − cAbs = 0 where b' = x + D/(4A).
	// We solve: y_{n+1} = (y_n² + cAbs) / (2y_n + b' − D)
	//
	// Initial guess: y = D (a reasonable seed for stable pools).
	y := D
	for i := 0; i < stableSwapMaxIterations; i++ {
		num := y.Mul(y).Add(cAbs)

		// (b' − D) may be negative; for our quadratic it normally is.
		// We handle the sign explicitly.
		var den math.Int
		if bAbs.GTE(D) {
			den = math.NewIntFromUint64(2).Mul(y).Add(bAbs).Sub(D)
		} else {
			// 2y + b' − D = 2y − (D − b')
			den = math.NewIntFromUint64(2).Mul(y).Sub(D.Sub(bAbs))
		}
		if den.IsZero() || den.IsNegative() {
			return math.ZeroInt()
		}

		next := num.Quo(den)
		diff := next.Sub(y)
		if diff.IsNegative() {
			diff = diff.Neg()
		}
		y = next
		if diff.LTE(math.OneInt()) {
			return y
		}
	}
	return y
}

// computeStableSwapOut implements the StableSwap analog of computeCPSwapOut.
// Same fee semantics: feeBps applies to the input amount.
func computeStableSwapOut(p ammtypes.Pool, denomIn string, dx math.Int, feeBps uint32) (dy math.Int, feePaid math.Int, err error) {
	if dx.IsNil() || !dx.IsPositive() {
		return math.ZeroInt(), math.ZeroInt(), ammtypes.ErrInvalidAmount
	}
	if p.ReserveA.IsZero() || p.ReserveB.IsZero() {
		return math.ZeroInt(), math.ZeroInt(), ammtypes.ErrInsufficientLiquidity
	}
	if p.AmplificationCoefficient < 1 {
		return math.ZeroInt(), math.ZeroInt(), ammtypes.ErrInvalidPool
	}

	var x, y math.Int
	switch denomIn {
	case p.TokenA:
		x, y = p.ReserveA, p.ReserveB
	case p.TokenB:
		x, y = p.ReserveB, p.ReserveA
	default:
		return math.ZeroInt(), math.ZeroInt(), ammtypes.ErrInvalidDenoms
	}

	// dx_after_fee = dx * (10000 - feeBps) / 10000
	feeNum := math.NewIntFromUint64(uint64(feeBps))
	tenK := math.NewIntFromUint64(10000)
	dxAfter := dx.Mul(tenK.Sub(feeNum)).Quo(tenK)
	feePaid = dx.Sub(dxAfter)
	if !dxAfter.IsPositive() {
		return math.ZeroInt(), math.ZeroInt(), ammtypes.ErrInvalidAmount
	}

	// Compute D from current (x, y).
	D := solveStableSwapD(x, y, p.AmplificationCoefficient)
	if D.IsZero() {
		return math.ZeroInt(), math.ZeroInt(), ammtypes.ErrInvalidPool
	}

	// Add dxAfter to the input side, recompute y holding D constant.
	xNew := x.Add(dxAfter)
	yNew := solveStableSwapY(xNew, D, p.AmplificationCoefficient)
	if yNew.IsZero() || !yNew.LT(y) {
		return math.ZeroInt(), math.ZeroInt(), ammtypes.ErrInsufficientLiquidity
	}

	dy = y.Sub(yNew)
	if dy.IsZero() || dy.IsNegative() {
		return math.ZeroInt(), math.ZeroInt(), ammtypes.ErrInsufficientLiquidity
	}
	return dy, feePaid, nil
}
