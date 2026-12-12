package types

import (
	"testing"

	"cosmossdk.io/math"
)

// A genesis epoch_info without total_minted is refused with an
// error, not a panic.
func TestGenesisNilTotalMintedRefused(t *testing.T) {
	g := DefaultGenesisState()
	if err := g.Validate(); err != nil {
		t.Fatalf("default genesis: %v", err)
	}
	g.EpochInfo.TotalMinted = math.Int{}
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panicked: %v", r)
		}
	}()
	if err := g.Validate(); err == nil {
		t.Fatal("accepted")
	}
}
