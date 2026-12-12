package app

import (
	"testing"

	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
)

// Every module that mints or burns must have an account with that permission,
// or the first call fails at runtime with "module account does not exist" and
// whatever it was moving is stranded. The bridge module had no entry at all
// until v3.2.0, which would have broken the first deposit on the first
// activated route.
func TestMintingModulesHaveAccounts(t *testing.T) {
	perms := map[string][]string{}
	for _, a := range moduleAccPerms {
		perms[a.Account] = a.Permissions
	}
	for _, name := range []string{"bridge", "erc20", "evm", "transfer", "precisebank"} {
		got, ok := perms[name]
		if !ok {
			t.Fatalf("module %q has no account in the permission table", name)
		}
		var minter, burner bool
		for _, p := range got {
			minter = minter || p == authtypes.Minter
			burner = burner || p == authtypes.Burner
		}
		if !minter || !burner {
			t.Fatalf("module %q needs Minter and Burner, has %v", name, got)
		}
	}
	// Amm and xqore only burn, rdk neither mints nor
	// burns; the table carries the grants the v3.2.3 handler left on the
	// stored accounts, so a new chain gets the same.
	for name, want := range map[string][2]bool{"amm": {false, true}, "xqore": {false, true}, "rdk": {false, false}} {
		got, ok := perms[name]
		if !ok {
			t.Fatalf("module %q has no account in the permission table", name)
		}
		var minter, burner bool
		for _, p := range got {
			minter = minter || p == authtypes.Minter
			burner = burner || p == authtypes.Burner
		}
		if minter != want[0] || burner != want[1] {
			t.Fatalf("module %q has %v, want minter=%v burner=%v", name, got, want[0], want[1])
		}
	}
	// Whatever is in the table is blocked from ordinary sends, except svm.
	blocked := map[string]bool{}
	for _, a := range blockAccAddrs {
		blocked[a] = true
	}
	if !blocked["bridge"] {
		t.Fatal("the bridge module account is not blocked from plain sends")
	}
	if blocked["svm"] {
		t.Fatal("svm must stay sendable")
	}
}
