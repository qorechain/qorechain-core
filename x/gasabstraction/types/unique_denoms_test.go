package types

import "testing"

func TestConfigRefusesDuplicateFeeDenoms(t *testing.T) {
	cfg := DefaultGasAbstractionConfig()
	if err := cfg.ValidateUniqueDenoms(); err != nil {
		t.Fatal(err)
	}
	cfg.AcceptedTokens = append(cfg.AcceptedTokens, AcceptedFeeToken{Denom: cfg.AcceptedTokens[0].Denom, ConversionRate: "2"})
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate (ValidateBasic's check) must not change: %v", err)
	}
	if cfg.ValidateUniqueDenoms() == nil || (GenesisState{Config: cfg}).Validate() == nil {
		t.Fatal("a duplicate fee denom passed")
	}
}
