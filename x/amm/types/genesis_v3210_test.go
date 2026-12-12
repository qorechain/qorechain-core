package types

import (
	"bytes"
	"testing"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// One pool per pair, and a pool with liquidity outstanding holds both tokens.
func TestGenesisPoolsUniquePairAndTwoSidedLiquidity(t *testing.T) {
	holder := sdk.AccAddress(bytes.Repeat([]byte{6}, 20)).String()
	two := func() *GenesisState {
		a := validPool()
		b := validPool()
		b.ID, b.LPDenom, b.TokenB = 2, LPDenomFor(2), "uqor"
		gs := DefaultGenesisState()
		gs.Pools = []Pool{a, b}
		gs.NextPoolID = 3
		gs.LPBalances = []LPBalance{
			{PoolID: 1, Holder: holder, Amount: a.LPSupply},
			{PoolID: 2, Holder: holder, Amount: b.LPSupply},
		}
		return gs
	}
	if err := two().Validate(); err != nil {
		t.Fatalf("valid pools refused: %v", err)
	}
	dup := two()
	dup.Pools[1].TokenB = dup.Pools[0].TokenB
	if err := dup.Validate(); err == nil {
		t.Fatal("two pools for one pair accepted")
	}
	oneSided := two()
	oneSided.Pools[1].ReserveB = math.ZeroInt()
	if err := oneSided.Validate(); err == nil {
		t.Fatal("pool with LP supply and an empty reserve accepted")
	}
	oneSidedA := two()
	oneSidedA.Pools[0].ReserveA = math.ZeroInt()
	if err := oneSidedA.Validate(); err == nil {
		t.Fatal("pool with LP supply and an empty reserve accepted")
	}
}
