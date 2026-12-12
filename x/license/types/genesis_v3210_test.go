package types

import (
	"bytes"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// Licences belong to accounts, the authority is an account and an expiry is
// never negative.
func TestGenesisLicenceAddressesAndExpiry(t *testing.T) {
	grantee := sdk.AccAddress(bytes.Repeat([]byte{4}, 20)).String()
	authority := sdk.AccAddress(bytes.Repeat([]byte{5}, 20)).String()
	base := func() GenesisState {
		return GenesisState{Authority: authority, Licenses: []License{{Grantee: grantee, FeatureID: FeatureValidatorOperator, ExpiresAt: 0}}}
	}
	if err := base().Validate(); err != nil {
		t.Fatalf("valid genesis refused: %v", err)
	}
	noAuth := base()
	noAuth.Authority = ""
	if err := noAuth.Validate(); err != nil {
		t.Fatalf("genesis without an authority refused: %v", err)
	}
	for name, mod := range map[string]func(*GenesisState){
		"grantee not bech32":   func(g *GenesisState) { g.Licenses[0].Grantee = "alice" },
		"authority not bech32": func(g *GenesisState) { g.Authority = "gov" },
		"negative expiry":      func(g *GenesisState) { g.Licenses[0].ExpiresAt = -1 },
	} {
		gs := base()
		mod(&gs)
		if err := gs.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
