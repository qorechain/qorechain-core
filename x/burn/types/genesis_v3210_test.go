package types

import (
	"testing"

	"cosmossdk.io/math"
)

func v3210BurnGenesis() *GenesisState {
	gs := DefaultGenesisState()
	gs.Stats = BurnStats{
		TotalBurned: math.NewInt(1_000),
		BurnsBySource: map[BurnSource]math.Int{
			BurnSourceGasFee:         math.NewInt(700),
			BurnSourceContractCreate: math.NewInt(300),
		},
		LastBurnHeight: 50,
	}
	// Pruned history: the records kept add up to less than the total.
	gs.Records = []BurnRecord{{Source: BurnSourceGasFee, Amount: math.NewInt(200), Height: 50}}
	gs.MilestoneState = MilestoneState{CumulativeTxCount: 2_000_000, LastTriggeredIndex: 0}
	return gs
}

// The burn totals agree with the records and per-source figures, and the
// milestone index stays inside the schedule.
func TestGenesisBurnTotalsAndMilestoneBound(t *testing.T) {
	if err := v3210BurnGenesis().Validate(); err != nil {
		t.Fatalf("chain-shaped genesis refused: %v", err)
	}
	if err := DefaultGenesisState().Validate(); err != nil {
		t.Fatalf("default genesis refused: %v", err)
	}
	for name, mod := range map[string]func(*GenesisState){
		"records above total": func(g *GenesisState) {
			g.Records = append(g.Records, BurnRecord{Source: BurnSourceGasFee, Amount: math.NewInt(900), Height: 51})
		},
		"by-source below total":  func(g *GenesisState) { g.Stats.BurnsBySource[BurnSourceGasFee] = math.NewInt(1) },
		"by-source above total":  func(g *GenesisState) { g.Stats.TotalBurned = math.NewInt(999) },
		"negative by-source":     func(g *GenesisState) { g.Stats.BurnsBySource[BurnSourceGasFee] = math.NewInt(-1) },
		"nil by-source":          func(g *GenesisState) { g.Stats.BurnsBySource[BurnSourceGasFee] = math.Int{} },
		"milestone index -2":     func(g *GenesisState) { g.MilestoneState.LastTriggeredIndex = -2 },
		"milestone index beyond": func(g *GenesisState) { g.MilestoneState.LastTriggeredIndex = 2 },
	} {
		gs := v3210BurnGenesis()
		mod(gs)
		if err := gs.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
