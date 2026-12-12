package types

import "testing"

// custody_summary_liability is a non-negative integer of lamports, or absent.
func TestGenesisCustodySummaryLiabilityValidated(t *testing.T) {
	for v, ok := range map[string]bool{
		"": true, "0": true, "12345": true, "340282366920938463463374607431768211456": true,
		"abc": false, "-5": false, "+5": false, " 5": false, "5.0": false, "0x10": false, "1e9": false,
	} {
		gs := DefaultGenesis()
		gs.CustodySummaryLiability = v
		if err := gs.Validate(); (err == nil) != ok {
			t.Errorf("%q: valid=%v, want %v (%v)", v, err == nil, ok, err)
		}
	}
}
