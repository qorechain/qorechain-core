package types

import (
	"testing"

	"cosmossdk.io/math"
)

func validateNoPanic(t *testing.T, g *GenesisState) (err error) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panicked: %v", r)
		}
	}()
	return g.Validate()
}

// Nil amounts are refused with an error, not a panic.
func TestNilAmountsAreRefusedNotPanicked(t *testing.T) {
	if err := DefaultGenesisState().Validate(); err != nil {
		t.Fatalf("default genesis: %v", err)
	}
	for name, mut := range map[string]func(*GenesisState){
		"registration_fee":       func(g *GenesisState) { g.Params.RegistrationFee = math.Int{} },
		"min_delegated_stake":    func(g *GenesisState) { g.Params.MinDelegatedStake = math.Int{} },
		"reward_share":           func(g *GenesisState) { g.Params.RewardShare = math.LegacyDec{} },
		"min_uptime_for_rewards": func(g *GenesisState) { g.Params.MinUptimeForRewards = math.LegacyDec{} },
		"stats total_rewards":    func(g *GenesisState) { g.Stats.TotalRewards = math.Int{} },
	} {
		t.Run(name, func(t *testing.T) {
			g := DefaultGenesisState()
			mut(g)
			if err := validateNoPanic(t, g); err == nil {
				t.Fatal("accepted")
			}
		})
	}
}
