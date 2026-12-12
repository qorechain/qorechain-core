package types

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/cosmos/cosmos-sdk/types/bech32"
)

func aaTestAddr(b byte) string {
	s, _ := bech32.ConvertAndEncode("qor", bytes.Repeat([]byte{b}, 20))
	return s
}

func aaTestAccount(b byte) AbstractAccount {
	return AbstractAccount{
		Address:     aaTestAddr(b),
		AccountType: "session_based",
		Owner:       aaTestAddr(b),
		SpendingRules: []SpendingRule{{
			ID: "r", DailyLimit: 10, PerTxLimit: 5, AllowedDenoms: []string{"uqor"}, Enabled: true,
		}},
		Authenticators: []Authenticator{{
			Scheme: SchemeEd25519, PubKey: bytes.Repeat([]byte{b}, 32), Permissions: []string{PermSend},
			Expiry: time.Unix(2_000_000_000, 0),
		}},
	}
}

// A schema-1 genesis has its accounts checked.
func TestGenesisSchema1AccountsValidated(t *testing.T) {
	g := DefaultGenesisState()
	g.Accounts = []AbstractAccount{aaTestAccount(1), aaTestAccount(2)}
	if err := g.Validate(); err != nil {
		t.Fatalf("valid accounts: %v", err)
	}
	for name, mut := range map[string]func(*AbstractAccount){
		"bad address":       func(a *AbstractAccount) { a.Address = "nope" },
		"duplicate account": func(a *AbstractAccount) { a.Address = aaTestAddr(1) },
		"bad owner":         func(a *AbstractAccount) { a.Owner = "nope" },
		"unbounded rule":    func(a *AbstractAccount) { a.SpendingRules[0] = SpendingRule{ID: "r", Enabled: true} },
		"short key":         func(a *AbstractAccount) { a.Authenticators[0].PubKey = make([]byte, 31) },
		"uncompressed secp": func(a *AbstractAccount) {
			a.Authenticators[0] = Authenticator{Scheme: SchemeSecp256k1, PubKey: append([]byte{4}, make([]byte, 64)...),
				Permissions: []string{PermSend}, Expiry: time.Unix(2_000_000_000, 0)}
		},
		"unknown permission": func(a *AbstractAccount) { a.Authenticators[0].Permissions = []string{"teleport"} },
		"unbounded authenticator rule": func(a *AbstractAccount) {
			a.Authenticators[0].SpendRule = &SpendingRule{ID: "k", Enabled: true}
		},
		"key linked twice": func(a *AbstractAccount) { a.Authenticators[0].PubKey = bytes.Repeat([]byte{1}, 32) },
	} {
		g := DefaultGenesisState()
		bad := aaTestAccount(2)
		mut(&bad)
		g.Accounts = []AbstractAccount{aaTestAccount(1), bad}
		if err := g.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	// A revoked authenticator does not hold its key in the index, so the key
	// may be linked again by another account.
	g = DefaultGenesisState()
	first, second := aaTestAccount(1), aaTestAccount(2)
	first.Authenticators[0].Revoked = true
	second.Authenticators[0].PubKey = bytes.Repeat([]byte{1}, 32)
	g.Accounts = []AbstractAccount{first, second}
	if err := g.Validate(); err != nil {
		t.Fatalf("a key relinked after revocation was refused: %v", err)
	}

	// Schema 0 files are not held to the account checks.
	g = DefaultGenesisState()
	g.Schema = 0
	bad := aaTestAccount(2)
	bad.Owner = "nope"
	bad.Authenticators = nil
	g.Accounts = []AbstractAccount{bad}
	if err := g.Validate(); err != nil {
		t.Fatalf("schema 0: %v", err)
	}
}

// The allowed_denoms cap (aa-allowed-denoms-cap) also holds for
// a schema-1 genesis, on account rules and on per-key spend rules; 64 is
// accepted, 65 refused.
func TestGenesisAllowedDenomsCapped(t *testing.T) {
	denoms := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("denom%d", i)
		}
		return out
	}
	for _, perKey := range []bool{false, true} {
		for _, n := range []int{MaxAllowedDenoms, MaxAllowedDenoms + 1} {
			acc := aaTestAccount(3)
			rule := SpendingRule{ID: "k", DailyLimit: 10, PerTxLimit: 5, AllowedDenoms: denoms(n), Enabled: true}
			if perKey {
				acc.Authenticators[0].SpendRule = &rule
			} else {
				acc.SpendingRules[0] = rule
			}
			g := DefaultGenesisState()
			g.Accounts = []AbstractAccount{acc}
			err := g.Validate()
			if (n <= MaxAllowedDenoms) != (err == nil) {
				t.Errorf("per-key=%v, %d denoms: err=%v", perKey, n, err)
			}
		}
	}
}
