package keeper

import (
	"cosmossdk.io/math"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
)

// computeCPSwapOut implements the Uniswap-V2 constant-product swap math:
//
//	dx_after_fee = dx * (10000 - feeBps) / 10000
//	dy           = (y * dx_after_fee) / (x + dx_after_fee)
//
// where (x, y) are the reserves of (denomIn, denomOut). All math is integer.
// feePaid is the fee taken from the input side, expressed in input denom.
//
// Returns ErrInvalidSwap if the input denom doesn't match either reserve,
// ErrInsufficientLiquidity if reserves are zero, or ErrInvalidAmount if dx
// is non-positive.
func computeCPSwapOut(p ammtypes.Pool, denomIn string, dx math.Int, feeBps uint32) (dy math.Int, feePaid math.Int, err error) {
	if dx.IsNil() || !dx.IsPositive() {
		return math.ZeroInt(), math.ZeroInt(), ammtypes.ErrInvalidAmount
	}
	if p.ReserveA.IsZero() || p.ReserveB.IsZero() {
		return math.ZeroInt(), math.ZeroInt(), ammtypes.ErrInsufficientLiquidity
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
	denom := math.NewIntFromUint64(10000)
	gross := dx.Mul(denom.Sub(feeNum))
	dxAfter := gross.Quo(denom)
	feePaid = dx.Sub(dxAfter)

	// Sanity guard: division-rounding should not make dxAfter zero unless
	// fee is 100% (rejected upstream by Validate).
	if !dxAfter.IsPositive() {
		return math.ZeroInt(), math.ZeroInt(), ammtypes.ErrInvalidAmount
	}

	// dy = (y * dxAfter) / (x + dxAfter)
	num := y.Mul(dxAfter)
	denomSum := x.Add(dxAfter)
	dy = num.Quo(denomSum)

	if dy.IsZero() {
		return math.ZeroInt(), math.ZeroInt(), ammtypes.ErrInsufficientLiquidity
	}
	return dy, feePaid, nil
}

// computeCPSwapIn solves the inverse: given target dy out, what dx_pre_fee is
// required? Algebraically (no fee):
//
//	dx_after_fee = (x * dy) / (y - dy)
//	dx_pre_fee   = ceil(dx_after_fee * 10000 / (10000 - feeBps))
//
// Returns ErrInsufficientLiquidity if dy >= y (not enough output reserves).
func computeCPSwapIn(p ammtypes.Pool, denomOut string, dy math.Int, feeBps uint32) (dx math.Int, feePaid math.Int, err error) {
	if dy.IsNil() || !dy.IsPositive() {
		return math.ZeroInt(), math.ZeroInt(), ammtypes.ErrInvalidAmount
	}
	if p.ReserveA.IsZero() || p.ReserveB.IsZero() {
		return math.ZeroInt(), math.ZeroInt(), ammtypes.ErrInsufficientLiquidity
	}

	var x, y math.Int
	switch denomOut {
	case p.TokenB:
		x, y = p.ReserveA, p.ReserveB
	case p.TokenA:
		x, y = p.ReserveB, p.ReserveA
	default:
		return math.ZeroInt(), math.ZeroInt(), ammtypes.ErrInvalidDenoms
	}

	if dy.GTE(y) {
		return math.ZeroInt(), math.ZeroInt(), ammtypes.ErrInsufficientLiquidity
	}

	// dx_after_fee = ceil((x * dy) / (y - dy))
	num := x.Mul(dy)
	den := y.Sub(dy)
	dxAfter := num.Quo(den)
	if !num.Mod(den).IsZero() {
		dxAfter = dxAfter.Add(math.OneInt())
	}

	// dx_pre_fee = ceil(dxAfter * 10000 / (10000 - feeBps))
	tenK := math.NewIntFromUint64(10000)
	feeNum := math.NewIntFromUint64(uint64(feeBps))
	dxNum := dxAfter.Mul(tenK)
	dxDen := tenK.Sub(feeNum)
	dx = dxNum.Quo(dxDen)
	if !dxNum.Mod(dxDen).IsZero() {
		dx = dx.Add(math.OneInt())
	}
	feePaid = dx.Sub(dxAfter)
	return dx, feePaid, nil
}

// computeAddLiquidity returns (lpMinted, dxUsed, dyUsed) given a desired
// (dx, dy) deposit. For the first deposit (LPSupply == 0): lpMinted =
// sqrt(dx * dy). For subsequent deposits: deposit-side proportional with
// the smaller ratio used, and the other side rebalanced.
//
// Caller is responsible for ensuring (denomA, denomB) match pool denoms in
// the right order (sorted lexicographically; pool stores TokenA < TokenB).
func computeAddLiquidity(p ammtypes.Pool, dx, dy math.Int) (lpMinted, dxUsed, dyUsed math.Int, err error) {
	if !dx.IsPositive() || !dy.IsPositive() {
		return math.ZeroInt(), math.ZeroInt(), math.ZeroInt(), ammtypes.ErrInvalidAmount
	}
	if p.LPSupply.IsZero() {
		// First deposit: LP = sqrt(dx * dy). Use cosmossdk.io/math integer sqrt.
		product := dx.Mul(dy)
		sq := isqrt(product)
		if sq.IsZero() {
			return math.ZeroInt(), math.ZeroInt(), math.ZeroInt(), ammtypes.ErrBelowMinLiquidity
		}
		return sq, dx, dy, nil
	}
	// Subsequent: pick the smaller ratio.
	// shareA = dx * LPSupply / ReserveA
	// shareB = dy * LPSupply / ReserveB
	shareA := dx.Mul(p.LPSupply).Quo(p.ReserveA)
	shareB := dy.Mul(p.LPSupply).Quo(p.ReserveB)
	if shareA.LT(shareB) {
		// dx is the binding side; rebalance dy so it matches.
		need := shareA.Mul(p.ReserveB).Quo(p.LPSupply)
		if !need.LTE(dy) || need.IsZero() {
			return math.ZeroInt(), math.ZeroInt(), math.ZeroInt(), ammtypes.ErrInvalidAmount
		}
		return shareA, dx, need, nil
	}
	if shareA.GT(shareB) {
		need := shareB.Mul(p.ReserveA).Quo(p.LPSupply)
		if !need.LTE(dx) || need.IsZero() {
			return math.ZeroInt(), math.ZeroInt(), math.ZeroInt(), ammtypes.ErrInvalidAmount
		}
		return shareB, need, dy, nil
	}
	// Perfectly balanced.
	return shareA, dx, dy, nil
}

// computeRemoveLiquidity returns (returnedA, returnedB) for burning lpAmount
// against pool p.
//
//	returnedA = lpAmount * ReserveA / LPSupply
//	returnedB = lpAmount * ReserveB / LPSupply
func computeRemoveLiquidity(p ammtypes.Pool, lpAmount math.Int) (math.Int, math.Int, error) {
	if !lpAmount.IsPositive() {
		return math.ZeroInt(), math.ZeroInt(), ammtypes.ErrInvalidLPAmount
	}
	if lpAmount.GT(p.LPSupply) {
		return math.ZeroInt(), math.ZeroInt(), ammtypes.ErrInsufficientLiquidity
	}
	if p.LPSupply.IsZero() {
		return math.ZeroInt(), math.ZeroInt(), ammtypes.ErrInsufficientLiquidity
	}
	retA := lpAmount.Mul(p.ReserveA).Quo(p.LPSupply)
	retB := lpAmount.Mul(p.ReserveB).Quo(p.LPSupply)
	return retA, retB, nil
}

// isqrt returns ⌊sqrt(x)⌋ for non-negative math.Int x via Newton iteration.
// Deterministic, integer-only.
func isqrt(x math.Int) math.Int {
	if x.IsNil() || x.IsNegative() || x.IsZero() {
		return math.ZeroInt()
	}
	if x.Equal(math.OneInt()) {
		return math.OneInt()
	}
	// Initial guess: x.
	z := x
	y := x.Add(math.OneInt()).Quo(math.NewIntFromUint64(2))
	for y.LT(z) {
		z = y
		y = x.Quo(z).Add(z).Quo(math.NewIntFromUint64(2))
	}
	return z
}
