package types

import (
	"math"
	"testing"
)

// A genesis configuration passes the same checks a configuration update runs.
func TestGenesisAIConfigFullValidation(t *testing.T) {
	if err := DefaultGenesisState().Validate(); err != nil {
		t.Fatalf("default genesis refused: %v", err)
	}
	for name, mod := range map[string]func(*GenesisState){
		"NaN anomaly threshold": func(g *GenesisState) { g.Config.AnomalyThreshold = math.NaN() },
		"NaN risk threshold":    func(g *GenesisState) { g.Config.RiskThreshold = math.NaN() },
		"empty routing":         func(g *GenesisState) { g.Config.RoutingStrategy = "" },
		"negative tx rate":      func(g *GenesisState) { g.Config.MaxTxPerMinute = -1 },
	} {
		gs := DefaultGenesisState()
		mod(gs)
		if err := gs.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
