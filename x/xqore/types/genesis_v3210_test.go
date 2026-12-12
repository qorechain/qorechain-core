package types

import (
	"bytes"
	"testing"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// Every position holds exactly as much xQORE as it has QOR locked, and
// belongs to an account.
func TestGenesisPositionsBackedOneForOne(t *testing.T) {
	owner := sdk.AccAddress(bytes.Repeat([]byte{3}, 20)).String()
	mk := func(owner string, locked, x int64) *GenesisState {
		gs := DefaultGenesisState()
		gs.Positions = []XQOREPosition{{Owner: owner, Locked: math.NewInt(locked), XBalance: math.NewInt(x)}}
		gs.TotalLocked = math.NewInt(locked)
		gs.TotalXQORE = math.NewInt(x)
		return gs
	}
	if err := mk(owner, 5_000_000, 5_000_000).Validate(); err != nil {
		t.Fatalf("backed position refused: %v", err)
	}
	if err := mk(owner, 1, 5_000_000).Validate(); err == nil {
		t.Fatal("unbacked xQORE accepted")
	}
	if err := mk(owner, 5_000_000, 1).Validate(); err == nil {
		t.Fatal("locked QOR without its xQORE accepted")
	}
	if err := mk("not-an-address", 5, 5).Validate(); err == nil {
		t.Fatal("non-account owner accepted")
	}
}
