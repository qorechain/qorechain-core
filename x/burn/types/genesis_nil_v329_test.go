package types

import (
	"strings"
	"testing"

	"cosmossdk.io/math"
)

// A value missing from a genesis file decodes as nil. Validate
// refuses it with an error instead of panicking in IsNegative.
func TestNilAmountsAreRefusedNotPanicked(t *testing.T) {
	if err := DefaultGenesisState().Validate(); err != nil {
		t.Fatalf("default genesis: %v", err)
	}
	for name, mut := range map[string]func(*GenesisState){
		"gas_burn_rate":        func(g *GenesisState) { g.Params.GasBurnRate = math.LegacyDec{} },
		"ai_service_burn_rate": func(g *GenesisState) { g.Params.AIServiceBurnRate = math.LegacyDec{} },
		"bridge_burn_rate":     func(g *GenesisState) { g.Params.BridgeBurnRate = math.LegacyDec{} },
		"failed_tx_burn_rate":  func(g *GenesisState) { g.Params.FailedTxBurnRate = math.LegacyDec{} },
		"contract_create_fee":  func(g *GenesisState) { g.Params.ContractCreateFee = math.Int{} },
		"burn_amount":          func(g *GenesisState) { g.Params.MilestoneBurnSchedule[0].BurnAmount = math.Int{} },
		"total_burned":         func(g *GenesisState) { g.Stats.TotalBurned = math.Int{} },
		"record amount": func(g *GenesisState) {
			g.Records = []BurnRecord{{Source: BurnSourceGasFee, Height: 1}}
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
			if name != "record amount" && name != "burn_amount" && !strings.Contains(err.Error(), name) {
				t.Fatalf("error %q does not name %s", err, name)
			}
		})
	}
}
