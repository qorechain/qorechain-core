package keeper

import (
	"encoding/json"
	"testing"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
)

// EndBlock refreshes a bounded number of pools per block.

func setEndBlockBound(t *testing.T, on bool) {
	t.Helper()
	prev := EndBlockBoundEnabled
	EndBlockBoundEnabled = func(sdk.Context) bool { return on }
	t.Cleanup(func() { EndBlockBoundEnabled = prev })
}

// storePools writes n active pools whose spot price is 2 and whose average is
// not yet set, so one EWMA step sets it to 2.
func storePools(t *testing.T, k Keeper, ctx sdk.Context, n int) {
	t.Helper()
	for i := 1; i <= n; i++ {
		p := ammtypes.Pool{
			ID: uint64(i), Type: ammtypes.PoolTypeConstantProduct, TokenA: "aaa", TokenB: "bbb",
			ReserveA: math.NewInt(1000), ReserveB: math.NewInt(2000), LPSupply: math.NewInt(1),
			Status: ammtypes.PoolStatusActive, WeightedAvgPrice: math.LegacyZeroDec(),
		}
		bz, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		k.store(ctx).Set(poolKey(p.ID), bz)
	}
}

func refreshed(t *testing.T, k Keeper, ctx sdk.Context, n int) int {
	t.Helper()
	c := 0
	for i := 1; i <= n; i++ {
		var p ammtypes.Pool
		if err := json.Unmarshal(k.store(ctx).Get(poolKey(uint64(i))), &p); err != nil {
			t.Fatal(err)
		}
		if !p.WeightedAvgPrice.IsNil() && p.WeightedAvgPrice.Equal(math.LegacyNewDec(2)) {
			c++
		}
	}
	return c
}

func TestEndBlockBoundOff_EveryPool(t *testing.T) {
	setEndBlockBound(t, false)
	k, ctx := newGenesisTestKeeper(t)
	n := MaxPoolsPerEndBlock + 30
	storePools(t, k, ctx, n)
	if err := k.EndBlock(ctx); err != nil {
		t.Fatal(err)
	}
	if got := refreshed(t, k, ctx, n); got != n {
		t.Fatalf("below the switch every pool is refreshed each block: %d of %d", got, n)
	}
	if k.store(ctx).Has(ammtypes.EndBlockCursorKey) {
		t.Fatal("below the switch no cursor is written")
	}
}

func TestEndBlockBoundOn_RoundRobin(t *testing.T) {
	setEndBlockBound(t, true)
	k, ctx := newGenesisTestKeeper(t)
	n := MaxPoolsPerEndBlock + 30
	storePools(t, k, ctx, n)

	if err := k.EndBlock(ctx); err != nil {
		t.Fatal(err)
	}
	if got := refreshed(t, k, ctx, n); got != MaxPoolsPerEndBlock {
		t.Fatalf("first block refreshed %d pools, want %d", got, MaxPoolsPerEndBlock)
	}
	if !k.store(ctx).Has(ammtypes.EndBlockCursorKey) {
		t.Fatal("a cursor must mark where the next block resumes")
	}

	// The second block finishes the round (30 pools) and wraps.
	if err := k.EndBlock(ctx); err != nil {
		t.Fatal(err)
	}
	if got := refreshed(t, k, ctx, n); got != n {
		t.Fatalf("after two blocks %d of %d pools refreshed", got, n)
	}
}

func TestEndBlockBoundOn_SmallChainUnchanged(t *testing.T) {
	setEndBlockBound(t, true)
	k, ctx := newGenesisTestKeeper(t)
	storePools(t, k, ctx, 5)
	if err := k.EndBlock(ctx); err != nil {
		t.Fatal(err)
	}
	if got := refreshed(t, k, ctx, 5); got != 5 {
		t.Fatalf("all pools fit in one block: %d of 5 refreshed", got)
	}
	if k.store(ctx).Has(ammtypes.EndBlockCursorKey) {
		t.Fatal("no cursor while every pool fits in one block")
	}
}
