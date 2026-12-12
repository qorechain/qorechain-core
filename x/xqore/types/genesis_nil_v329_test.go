package types

import (
	"testing"

	"cosmossdk.io/math"
)

// Nil amounts are refused with an error, not a panic.
func TestNilAmountsAreRefusedNotPanicked(t *testing.T) {
	if err := DefaultGenesisState().Validate(); err != nil {
		t.Fatalf("default genesis: %v", err)
	}
	for name, mut := range map[string]func(*GenesisState){
		"min_lock_amount":   func(g *GenesisState) { g.Params.MinLockAmount = math.Int{} },
		"penalty_rate":      func(g *GenesisState) { g.Params.ExitPenaltySchedule[0].PenaltyRate = math.LegacyDec{} },
		"penalty_burn_rate": func(g *GenesisState) { g.Params.PenaltyBurnRate = math.LegacyDec{} },
		"total_locked":      func(g *GenesisState) { g.TotalLocked = math.Int{} },
		"total_xqore":       func(g *GenesisState) { g.TotalXQORE = math.Int{} },
		"position locked": func(g *GenesisState) {
			g.Positions = []XQOREPosition{{Owner: "a", XBalance: math.ZeroInt()}}
		},
		"position x_balance": func(g *GenesisState) {
			g.Positions = []XQOREPosition{{Owner: "a", Locked: math.ZeroInt()}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			g := DefaultGenesisState()
			mut(g)
			var err error
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("panicked: %v", r)
					}
				}()
				err = g.Validate()
			}()
			if err == nil {
				t.Fatal("accepted")
			}
		})
	}
}
