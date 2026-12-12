package types

import (
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

type GenesisState struct {
	Licenses  []License `json:"licenses"`
	Authority string    `json:"authority"`
}

func DefaultGenesisState() *GenesisState {
	return &GenesisState{
		Licenses:  []License{},
		Authority: "",
	}
}

func (gs GenesisState) Validate() error {
	// The authority grants and revokes every licence; when set it must be an
	// account, as MsgUpdateAuthority requires.
	if gs.Authority != "" {
		if _, err := sdk.AccAddressFromBech32(gs.Authority); err != nil {
			return fmt.Errorf("invalid license authority %q: %w", gs.Authority, err)
		}
	}
	seen := make(map[string]bool)
	for _, l := range gs.Licenses {
		key := l.Grantee + "/" + l.FeatureID
		if seen[key] {
			return fmt.Errorf("duplicate license: %s", key)
		}
		seen[key] = true
		if l.Grantee == "" {
			return fmt.Errorf("license grantee cannot be empty")
		}
		if !IsValidFeatureID(l.FeatureID) {
			return fmt.Errorf("invalid feature ID in genesis: %s", l.FeatureID)
		}
		// A licence belongs to an account; the chain looks it up by the
		// account's address, so a grantee that is not one names nobody.
		if _, err := sdk.AccAddressFromBech32(l.Grantee); err != nil {
			return fmt.Errorf("license %s: invalid grantee: %w", key, err)
		}
		// A negative expiry is refused when granting; zero means no expiry.
		if l.ExpiresAt < 0 {
			return fmt.Errorf("license %s: expires_at %d is negative", key, l.ExpiresAt)
		}
	}
	return nil
}
