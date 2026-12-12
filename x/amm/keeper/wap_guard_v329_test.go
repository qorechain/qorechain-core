package keeper

import (
	"encoding/json"
	"math/big"
	"testing"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
)

// From amm-wap-range-guard the end-of-block
// average price step leaves a pool outside the decimal range untouched and
// can never panic.

func setWAPGuard(t *testing.T, on bool) {
	t.Helper()
	prev := WAPRangeGuardEnabled
	WAPRangeGuardEnabled = func(sdk.Context) bool { return on }
	t.Cleanup(func() { WAPRangeGuardEnabled = prev })
}

func pow2(n uint) math.Int { return math.NewIntFromBigInt(new(big.Int).Lsh(big.NewInt(1), n)) }

func putPool(t *testing.T, k Keeper, ctx sdk.Context, id uint64, a, b math.Int, avg math.LegacyDec) []byte {
	t.Helper()
	p := ammtypes.Pool{
		ID: id, Type: ammtypes.PoolTypeConstantProduct, TokenA: "aaa", TokenB: "bbb",
		ReserveA: a, ReserveB: b, LPSupply: math.NewInt(1),
		Status: ammtypes.PoolStatusActive, WeightedAvgPrice: avg,
	}
	bz, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	k.store(ctx).Set(poolKey(id), bz)
	return bz
}

func endBlockPanics(k Keeper, ctx sdk.Context) (p any) {
	defer func() { p = recover() }()
	_ = k.EndBlock(ctx)
	return nil
}

// Boundary of the spot price: floor(B/A) below 2^200 is stepped, at 2^200 and
// above the pool keeps its record. Both EndBlock paths (all pools, and the
// amm-endblock-bound round robin) apply the guard.
func TestWAPGuard_SpotBoundary(t *testing.T) {
	for _, bounded := range []bool{false, true} {
		setEndBlockBound(t, bounded)
		setWAPGuard(t, true)
		k, ctx := newGenesisTestKeeper(t)
		under := putPool(t, k, ctx, 1, math.OneInt(), pow2(WAPMaxBits).SubRaw(1), math.LegacyZeroDec())
		at := putPool(t, k, ctx, 2, math.OneInt(), pow2(WAPMaxBits), math.LegacyZeroDec())
		over := putPool(t, k, ctx, 3, math.OneInt(), pow2(WAPMaxBits+1), math.LegacyZeroDec())
		if p := endBlockPanics(k, ctx); p != nil {
			t.Fatalf("bounded=%v: panic %v", bounded, p)
		}
		if string(k.store(ctx).Get(poolKey(1))) == string(under) {
			t.Fatalf("bounded=%v: a pool just under the bound was not stepped", bounded)
		}
		if string(k.store(ctx).Get(poolKey(2))) != string(at) || string(k.store(ctx).Get(poolKey(3))) != string(over) {
			t.Fatalf("bounded=%v: a pool at/over the bound was written", bounded)
		}
	}
}

// Boundary of the stored average: an average below 2^200 is stepped, one at
// 2^200 is left alone.
func TestWAPGuard_AverageBoundary(t *testing.T) {
	setWAPGuard(t, true)
	k, ctx := newGenesisTestKeeper(t)
	maxDec := math.LegacyNewDecFromInt(pow2(WAPMaxBits))
	under := putPool(t, k, ctx, 1, math.NewInt(1000), math.NewInt(2000), maxDec.Sub(math.LegacyOneDec()))
	at := putPool(t, k, ctx, 2, math.NewInt(1000), math.NewInt(2000), maxDec)
	if p := endBlockPanics(k, ctx); p != nil {
		t.Fatal(p)
	}
	if string(k.store(ctx).Get(poolKey(1))) == string(under) {
		t.Fatal("an average just under the bound was not stepped")
	}
	if string(k.store(ctx).Get(poolKey(2))) != string(at) {
		t.Fatal("an average at the bound was stepped")
	}
}

// A pool forged into state with values that overflow the EWMA step: from the
// switch EndBlock does not panic, the pool is unchanged and the other pools
// are still stepped. Below the switch the same state panics, as on v3.2.9
// without the fix: that panic is a chain halt, which is what the guard closes.
func TestWAPGuard_ForgedOverflowingPool(t *testing.T) {
	forge := func(k Keeper, ctx sdk.Context) ([]byte, []byte) {
		huge := putPool(t, k, ctx, 1, math.OneInt(), pow2(250), math.LegacyNewDecFromInt(pow2(250)))
		maxRes := putPool(t, k, ctx, 2, math.OneInt(), math.NewIntFromBigInt(new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))), math.LegacyZeroDec())
		putPool(t, k, ctx, 3, math.NewInt(1000), math.NewInt(2000), math.LegacyZeroDec())
		return huge, maxRes
	}

	setWAPGuard(t, true)
	k, ctx := newGenesisTestKeeper(t)
	huge, maxRes := forge(k, ctx)
	for n := 0; n < 3; n++ {
		if p := endBlockPanics(k, ctx); p != nil {
			t.Fatalf("EndBlock %d panicked with the guard on: %v", n, p)
		}
	}
	if string(k.store(ctx).Get(poolKey(1))) != string(huge) || string(k.store(ctx).Get(poolKey(2))) != string(maxRes) {
		t.Fatal("an out-of-range pool was written")
	}
	if refreshed(t, k, ctx, 3) < 1 {
		t.Fatal("the in-range pool was not stepped")
	}

	setWAPGuard(t, false)
	k, ctx = newGenesisTestKeeper(t)
	forge(k, ctx)
	if p := endBlockPanics(k, ctx); p == nil {
		t.Fatal("below the switch the forged pool no longer panics; update the test and the guard's rationale")
	}
}

// In range, the guarded step writes exactly what the historical step writes.
func TestWAPGuard_SameResultInRange(t *testing.T) {
	run := func(on bool) []byte {
		setWAPGuard(t, on)
		k, ctx := newGenesisTestKeeper(t)
		putPool(t, k, ctx, 1, math.NewInt(12345), pow2(190), math.LegacyNewDec(777))
		for i := 0; i < 5; i++ {
			if err := k.EndBlock(ctx); err != nil {
				t.Fatal(err)
			}
		}
		return k.store(ctx).Get(poolKey(1))
	}
	if string(run(true)) != string(run(false)) {
		t.Fatal("the guard changed an in-range result")
	}
}
