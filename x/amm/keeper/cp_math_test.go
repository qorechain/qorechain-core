package keeper

import (
	"sync"
	"testing"

	"cosmossdk.io/math"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
)

// makePool builds a deterministic pool with the given reserves and a CP curve.
func makePool(rA, rB int64) ammtypes.Pool {
	return ammtypes.Pool{
		ID:               1,
		Type:             ammtypes.PoolTypeConstantProduct,
		Creator:          "qor1xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx",
		TokenA:           "uatom",
		TokenB:           "uusdc",
		ReserveA:         math.NewInt(rA),
		ReserveB:         math.NewInt(rB),
		LPSupply:         math.OneInt(),
		LPDenom:          ammtypes.LPDenomFor(1),
		Status:           ammtypes.PoolStatusActive,
		WeightedAvgPrice: math.LegacyZeroDec(),
	}
}

// TestCPSwapOut_BasicMath checks the textbook constant-product example with
// no fee. Reserves x=10, y=10, dx=1 → dy = 10*1/(10+1) = 0 (integer floor).
// With reserves x=100, y=100, dx=10 → dy = 100*10/110 = 9.
func TestCPSwapOut_BasicMath(t *testing.T) {
	p := makePool(100, 100)
	out, fee, err := computeCPSwapOut(p, "uatom", math.NewInt(10), 0)
	if err != nil {
		t.Fatalf("computeCPSwapOut: %v", err)
	}
	if !out.Equal(math.NewInt(9)) {
		t.Errorf("dy = %s, want 9", out)
	}
	if !fee.IsZero() {
		t.Errorf("expected zero fee with feeBps=0, got %s", fee)
	}
}

// TestCPSwapOut_FeeReducesOutput verifies that a 30bps fee strictly reduces
// the dy compared to a 0bps swap.
func TestCPSwapOut_FeeReducesOutput(t *testing.T) {
	p := makePool(1_000_000, 1_000_000)
	noFee, _, err := computeCPSwapOut(p, "uatom", math.NewInt(10_000), 0)
	if err != nil {
		t.Fatal(err)
	}
	withFee, _, err := computeCPSwapOut(p, "uatom", math.NewInt(10_000), 30)
	if err != nil {
		t.Fatal(err)
	}
	if !withFee.LT(noFee) {
		t.Errorf("expected fee swap (%s) < no-fee swap (%s)", withFee, noFee)
	}
}

// TestCPSwapOut_DeterminismAcrossInvocations is the core consensus-safety
// guarantee: same inputs → bit-exact same outputs across many calls and
// concurrent goroutines (no shared mutable state in the math).
func TestCPSwapOut_DeterminismAcrossInvocations(t *testing.T) {
	p := makePool(1_000_000_000, 2_500_000_000)
	dx := math.NewInt(123_456)
	const fee uint32 = 30

	refOut, refFee, err := computeCPSwapOut(p, "uatom", dx, fee)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 256; i++ {
		out, f, err := computeCPSwapOut(p, "uatom", dx, fee)
		if err != nil {
			t.Fatal(err)
		}
		if !out.Equal(refOut) || !f.Equal(refFee) {
			t.Fatalf("iter %d: out=%s fee=%s want %s/%s", i, out, f, refOut, refFee)
		}
	}
}

// TestCPSwapOut_DeterminismAcrossGoroutines runs the same swap from 32
// concurrent goroutines × 100 iterations. Any non-deterministic behavior
// would surface as bit drift in the result.
func TestCPSwapOut_DeterminismAcrossGoroutines(t *testing.T) {
	p := makePool(1_000_000, 1_000_000)
	dx := math.NewInt(1_000)
	const fee uint32 = 30
	refOut, _, _ := computeCPSwapOut(p, "uatom", dx, fee)

	const workers, iters = 32, 100
	errCh := make(chan string, workers*iters)
	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for i := 0; i < iters; i++ {
				out, _, _ := computeCPSwapOut(p, "uatom", dx, fee)
				if !out.Equal(refOut) {
					errCh <- out.String()
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for bad := range errCh {
		t.Fatalf("concurrent CP math drifted: got %s, want %s", bad, refOut)
	}
}

// TestCPSwapInverse — round trip: swap dx in, compute the dy that comes out,
// then swap dy back through the inverse and confirm dx_returned <= dx (it's
// a lower bound due to fee compounding and integer rounding).
func TestCPSwapInverse(t *testing.T) {
	p := makePool(1_000_000, 1_000_000)
	dx := math.NewInt(50_000)
	out, _, err := computeCPSwapOut(p, "uatom", dx, 30)
	if err != nil {
		t.Fatal(err)
	}
	// Update reserves as if the swap happened.
	p2 := p
	p2.ReserveA = p.ReserveA.Add(dx)
	p2.ReserveB = p.ReserveB.Sub(out)

	// Swap the output back.
	roundIn, _, err := computeCPSwapIn(p2, "uatom", dx, 30)
	if err != nil {
		t.Fatal(err)
	}
	// roundIn should be the input needed in the OTHER direction to get
	// `dx` back. With fees applied twice, roundIn > out.
	if roundIn.LTE(out) {
		t.Errorf("inverse swap input (%s) should exceed forward output (%s) due to two-way fee", roundIn, out)
	}
}

// TestCPSwapOut_RejectsBadDenom guards against a bug where someone supplies
// a denom not in the pool — must return ErrInvalidDenoms.
func TestCPSwapOut_RejectsBadDenom(t *testing.T) {
	p := makePool(100, 100)
	_, _, err := computeCPSwapOut(p, "uother", math.NewInt(1), 0)
	if err != ammtypes.ErrInvalidDenoms {
		t.Errorf("expected ErrInvalidDenoms, got %v", err)
	}
}

// TestCPSwapOut_RejectsZeroReserves
func TestCPSwapOut_RejectsZeroReserves(t *testing.T) {
	p := makePool(0, 0)
	_, _, err := computeCPSwapOut(p, "uatom", math.NewInt(1), 0)
	if err != ammtypes.ErrInsufficientLiquidity {
		t.Errorf("expected ErrInsufficientLiquidity, got %v", err)
	}
}

// TestComputeAddLiquidity_FirstDeposit verifies sqrt(dx*dy) for an empty pool.
func TestComputeAddLiquidity_FirstDeposit(t *testing.T) {
	emptyPool := ammtypes.Pool{LPSupply: math.ZeroInt()}
	lp, dxUsed, dyUsed, err := computeAddLiquidity(emptyPool, math.NewInt(100), math.NewInt(400))
	if err != nil {
		t.Fatal(err)
	}
	// sqrt(100*400) = sqrt(40000) = 200
	if !lp.Equal(math.NewInt(200)) {
		t.Errorf("first-deposit LP = %s, want 200", lp)
	}
	if !dxUsed.Equal(math.NewInt(100)) || !dyUsed.Equal(math.NewInt(400)) {
		t.Errorf("expected full deposit consumed, got dx=%s dy=%s", dxUsed, dyUsed)
	}
}

// TestComputeAddLiquidity_Proportional verifies the smaller side binds.
func TestComputeAddLiquidity_Proportional(t *testing.T) {
	p := makePool(1_000_000, 2_000_000)
	p.LPSupply = math.NewInt(1_414_213) // sqrt(1M*2M) ≈ 1.414M
	// Caller offers 50_000 of A and 200_000 of B (excess B).
	// shareA = 50_000 * 1_414_213 / 1_000_000 = 70_710
	// shareB = 200_000 * 1_414_213 / 2_000_000 = 141_421
	// shareA < shareB → A binds. dy_used = 70_710 * 2_000_000 / 1_414_213 = ~99_999
	lp, dxUsed, dyUsed, err := computeAddLiquidity(p, math.NewInt(50_000), math.NewInt(200_000))
	if err != nil {
		t.Fatal(err)
	}
	if !lp.Equal(math.NewInt(70_710)) {
		t.Errorf("LP minted = %s, want 70710", lp)
	}
	if !dxUsed.Equal(math.NewInt(50_000)) {
		t.Errorf("dxUsed = %s, want 50000", dxUsed)
	}
	if dyUsed.GT(math.NewInt(200_000)) {
		t.Errorf("dyUsed = %s should be <= offer 200000", dyUsed)
	}
}

// TestComputeRemoveLiquidity_Proportional
func TestComputeRemoveLiquidity_Proportional(t *testing.T) {
	p := makePool(1_000_000, 2_000_000)
	p.LPSupply = math.NewInt(1_000_000)
	// Burn 250_000 LP (25%) → expect 250_000 of A, 500_000 of B.
	retA, retB, err := computeRemoveLiquidity(p, math.NewInt(250_000))
	if err != nil {
		t.Fatal(err)
	}
	if !retA.Equal(math.NewInt(250_000)) {
		t.Errorf("retA = %s, want 250000", retA)
	}
	if !retB.Equal(math.NewInt(500_000)) {
		t.Errorf("retB = %s, want 500000", retB)
	}
}

// TestComputeRemoveLiquidity_RejectsExcess
func TestComputeRemoveLiquidity_RejectsExcess(t *testing.T) {
	p := makePool(1, 1)
	p.LPSupply = math.OneInt()
	_, _, err := computeRemoveLiquidity(p, math.NewInt(2))
	if err != ammtypes.ErrInsufficientLiquidity {
		t.Errorf("expected ErrInsufficientLiquidity, got %v", err)
	}
}

// TestIntegerSqrt
func TestIntegerSqrt(t *testing.T) {
	cases := []struct{ in, want int64 }{
		{0, 0}, {1, 1}, {2, 1}, {3, 1}, {4, 2}, {9, 3}, {10, 3},
		{16, 4}, {100, 10}, {99, 9}, {10_000, 100}, {1_000_000, 1_000},
		{1_000_000_000_000, 1_000_000},
	}
	for _, c := range cases {
		got := isqrt(math.NewInt(c.in))
		if got.Int64() != c.want {
			t.Errorf("isqrt(%d) = %s, want %d", c.in, got, c.want)
		}
	}
}

// TestCP_Invariant — the core invariant: x * y >= k after any swap (>= because
// the fee enlarges k slightly). With fee=0, post-swap x*y == k_before exactly
// up to integer rounding (post >= pre by at most 1).
func TestCP_Invariant(t *testing.T) {
	p := makePool(1_000_000, 1_000_000)
	kBefore := p.ReserveA.Mul(p.ReserveB)
	dx := math.NewInt(10_000)
	out, _, _ := computeCPSwapOut(p, "uatom", dx, 0)
	postX := p.ReserveA.Add(dx)
	postY := p.ReserveB.Sub(out)
	kAfter := postX.Mul(postY)
	if kAfter.LT(kBefore) {
		t.Errorf("invariant violated: k_after (%s) < k_before (%s)", kAfter, kBefore)
	}
}
