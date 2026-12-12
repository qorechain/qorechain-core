package types

import "testing"

// The genesis-only parameters are bounded.
func TestParamsGenesisOnlyFieldBounds(t *testing.T) {
	if err := DefaultParams().Validate(); err != nil {
		t.Fatalf("defaults: %v", err)
	}
	for name, mut := range map[string]func(*Params){
		"max_change_conservative negative": func(p *Params) { p.MaxChangeConservative = "-0.1" },
		"max_change_conservative above 1":  func(p *Params) { p.MaxChangeConservative = "1.5" },
		"max_change_autonomous negative":   func(p *Params) { p.MaxChangeAutonomous = "-0.25" },
		"max_change_autonomous above 1":    func(p *Params) { p.MaxChangeAutonomous = "2" },
		"validator set size zero":          func(p *Params) { p.DefaultValidatorSetSize = 0 },
		"validator set size huge":          func(p *Params) { p.DefaultValidatorSetSize = MaxDefaultValidatorSetSize + 1 },
		"observation interval huge":        func(p *Params) { p.ObservationInterval = MaxObservationInterval + 1 },
	} {
		p := DefaultParams()
		mut(&p)
		if err := p.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// The edges are accepted.
	p := DefaultParams()
	p.MaxChangeConservative, p.MaxChangeAutonomous = "0", "1"
	p.DefaultValidatorSetSize, p.ObservationInterval = MaxDefaultValidatorSetSize, MaxObservationInterval
	if err := p.Validate(); err != nil {
		t.Fatalf("edges: %v", err)
	}
}

// Negative agent counters are refused; a status mode that
// differs from params.agent_mode is not.
func TestGenesisAgentCounters(t *testing.T) {
	for name, mut := range map[string]func(*GenesisState){
		"last_observation_at": func(g *GenesisState) { g.AgentStatus.LastObservationAt = -1 },
		"last_action_at":      func(g *GenesisState) { g.AgentStatus.LastActionAt = -1 },
		"blocks_since_revert": func(g *GenesisState) { g.AgentStatus.BlocksSinceRevert = -1 },
	} {
		g := DefaultGenesis()
		mut(g)
		if err := g.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	g := DefaultGenesis()
	g.AgentStatus.Mode = AgentModePaused
	if err := g.Validate(); err != nil {
		t.Fatalf("a status mode other than the params mode was refused: %v", err)
	}
}
