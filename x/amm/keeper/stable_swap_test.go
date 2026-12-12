package keeper

import (
	"sync"
	"testing"

	"cosmossdk.io/math"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
)

// makeStablePool builds a stable-swap pool with given (x, y, A).
func makeStablePool(rA, rB int64, A uint32) ammtypes.Pool {
	return ammtypes.Pool{
		ID:                       1,
		Type:                     ammtypes.PoolTypeStableSwap,
		Creator:                  "qor1xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx",
		TokenA:                   "uusdc",
		TokenB:                   "uusdt",
		ReserveA:                 math.NewInt(rA),
		ReserveB:                 math.NewInt(rB),
		LPSupply:                 math.OneInt(),
		LPDenom:                  ammtypes.LPDenomFor(1),
		Status:                   ammtypes.PoolStatusActive,
		WeightedAvgPrice:         math.LegacyZeroDec(),
		AmplificationCoefficient: A,
	}
}

// TestSolveStableSwapD_Balanced — for a balanced 2-asset pool with x = y,
// the invariant D should equal x + y exactly (the "sum baseline" — Curve's
// degenerate case where A doesn't matter).
func TestSolveStableSwapD_Balanced(t *testing.T) {
	x := math.NewInt(1_000_000)
	y := math.NewInt(1_000_000)
	D := solveStableSwapD(x, y, 100)
	want := x.Add(y) // 2_000_000
	// Newton iteration may oscillate ±1 around the true value at integer
	// precision. Accept anything within 2 of the analytic answer.
	diff := D.Sub(want)
	if diff.IsNegative() {
		diff = diff.Neg()
	}
	if diff.GT(math.NewIntFromUint64(2)) {
		t.Errorf("solveStableSwapD(balanced 1M/1M, A=100) = %s, want %s ±2", D, want)
	}
}

// TestSolveStableSwapD_Determinism is the consensus-safety guarantee.
func TestSolveStableSwapD_Determinism(t *testing.T) {
	cases := []struct {
		x, y int64
		A    uint32
	}{
		{1_000_000, 1_000_000, 100},
		{1_000_000, 999_500, 100},
		{500_000, 1_000_000, 200},
		{2_000_000_000, 2_500_000_000, 50},
		{1, 1_000_000, 1000},
	}
	for _, c := range cases {
		x, y := math.NewInt(c.x), math.NewInt(c.y)
		ref := solveStableSwapD(x, y, c.A)
		for i := 0; i < 256; i++ {
			got := solveStableSwapD(x, y, c.A)
			if !got.Equal(ref) {
				t.Fatalf("solveStableSwapD(%d,%d,%d) iter %d not deterministic: %s != %s",
					c.x, c.y, c.A, i, got, ref)
			}
		}
	}
}

// TestSolveStableSwapD_DeterminismAcrossGoroutines
func TestSolveStableSwapD_DeterminismAcrossGoroutines(t *testing.T) {
	x := math.NewInt(1_000_000_000)
	y := math.NewInt(1_500_000_000)
	const A uint32 = 200
	ref := solveStableSwapD(x, y, A)

	const workers, iters = 32, 50
	var wg sync.WaitGroup
	wg.Add(workers)
	errCh := make(chan string, workers*iters)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				got := solveStableSwapD(x, y, A)
				if !got.Equal(ref) {
					errCh <- got.String()
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for bad := range errCh {
		t.Fatalf("concurrent solveStableSwapD drifted: got %s, want %s", bad, ref)
	}
}

// TestComputeStableSwapOut_LowSlippageNearEquilibrium — the whole point of
// stable-swap is lower slippage than CP for stable-pair swaps near
// equilibrium. With reserves 1M/1M, A=100, fee=0, swapping 1000 uusdc:
//   - CP would give back floor(1_000 * 1_000_000 / 1_001_000) = 999
//   - Stable should give back ~999-1000 (near-1:1)
//
// The test asserts stable_out >= cp_out (i.e., never worse than CP).
func TestComputeStableSwapOut_LowSlippageNearEquilibrium(t *testing.T) {
	stable := makeStablePool(1_000_000, 1_000_000, 100)
	cp := stable
	cp.Type = ammtypes.PoolTypeConstantProduct

	dx := math.NewInt(1_000)
	stableOut, _, err := computeStableSwapOut(stable, "uusdc", dx, 0)
	if err != nil {
		t.Fatalf("stable swap: %v", err)
	}
	cpOut, _, err := computeCPSwapOut(cp, "uusdc", dx, 0)
	if err != nil {
		t.Fatalf("cp swap: %v", err)
	}
	if stableOut.LT(cpOut) {
		t.Errorf("stable swap output (%s) should be >= CP swap output (%s) near equilibrium",
			stableOut, cpOut)
	}
}

// TestComputeStableSwapOut_RejectsBadDenom
func TestComputeStableSwapOut_RejectsBadDenom(t *testing.T) {
	p := makeStablePool(1_000_000, 1_000_000, 100)
	_, _, err := computeStableSwapOut(p, "uother", math.NewInt(1), 0)
	if err != ammtypes.ErrInvalidDenoms {
		t.Errorf("expected ErrInvalidDenoms, got %v", err)
	}
}

// TestComputeStableSwapOut_RejectsZeroReserves
func TestComputeStableSwapOut_RejectsZeroReserves(t *testing.T) {
	p := makeStablePool(0, 0, 100)
	_, _, err := computeStableSwapOut(p, "uusdc", math.NewInt(1), 0)
	if err != ammtypes.ErrInsufficientLiquidity {
		t.Errorf("expected ErrInsufficientLiquidity, got %v", err)
	}
}

// TestComputeStableSwapOut_RejectsZeroAmplification
func TestComputeStableSwapOut_RejectsZeroAmplification(t *testing.T) {
	p := makeStablePool(1_000_000, 1_000_000, 0)
	_, _, err := computeStableSwapOut(p, "uusdc", math.NewInt(1), 0)
	if err != ammtypes.ErrInvalidPool {
		t.Errorf("expected ErrInvalidPool, got %v", err)
	}
}

// TestStableSwapMaxIterations_BoundsTermination — even on pathological
// inputs, the Newton solver must terminate within stableSwapMaxIterations.
// We can't directly observe the iteration count, but a nonsense return
// value (zero or negative) for a normal input would imply non-termination
// or failure — assert positivity for in-range inputs.
func TestStableSwapMaxIterations_BoundsTermination(t *testing.T) {
	// Highly skewed pool: 1 vs 1M, A=5000 (max).
	D := solveStableSwapD(math.NewInt(1), math.NewInt(1_000_000), 5000)
	if !D.IsPositive() {
		t.Errorf("solveStableSwapD on skewed input did not converge to positive: %s", D)
	}
}

// TestStableSwapInvariant_DPreservedOnSwap — after a stable-swap with
// no fee, the invariant D computed from new reserves should be very close
// to the original D (within Newton-iteration rounding tolerance).
func TestStableSwapInvariant_DPreservedOnSwap(t *testing.T) {
	p := makeStablePool(1_000_000, 1_000_000, 100)
	dBefore := solveStableSwapD(p.ReserveA, p.ReserveB, p.AmplificationCoefficient)

	dx := math.NewInt(50_000)
	dy, _, err := computeStableSwapOut(p, "uusdc", dx, 0)
	if err != nil {
		t.Fatal(err)
	}
	rA := p.ReserveA.Add(dx)
	rB := p.ReserveB.Sub(dy)
	dAfter := solveStableSwapD(rA, rB, p.AmplificationCoefficient)

	// D drift from integer rounding can be up to a few hundred units on
	// large pools. Bound it loosely at 0.1% of D.
	tolerance := dBefore.Quo(math.NewIntFromUint64(1000))
	diff := dAfter.Sub(dBefore)
	if diff.IsNegative() {
		diff = diff.Neg()
	}
	if diff.GT(tolerance) {
		t.Errorf("D drifted: before=%s after=%s diff=%s tolerance=%s",
			dBefore, dAfter, diff, tolerance)
	}
}
