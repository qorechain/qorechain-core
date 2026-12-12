package types

import (
	"bytes"
	"testing"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

func okEVMWindow(addr string) GenesisEVMWindow {
	return GenesisEVMWindow{Address: addr, Window: EVMAuthWindow{OpenedHeight: 100, ExpiryHeight: 100 + MaxEVMWindowBlocks,
		MaxTxs: MaxEVMWindowTxs, UsedTxs: 3, MaxValue: sdkmath.NewInt(1_000), UsedValue: sdkmath.NewInt(1_000)}}
}

// Genesis EVM windows and EIP-7702 consents carry no authorisation a
// message could not have opened.
func TestGenesisEVMWindowAndConsentBounds(t *testing.T) {
	addr := sdk.AccAddress(bytes.Repeat([]byte{0x31}, 20)).String()
	ok := DefaultGenesisState()
	ok.EVMWindows = []GenesisEVMWindow{okEVMWindow(addr)}
	ok.EVMDelegationConsents = []GenesisEVMDelegationConsent{{Address: addr, Consent: EVMDelegationConsent{
		Delegate: "0x" + "11" + "00000000000000000000000000000000000000", GrantedHeight: 5, ExpiryHeight: 5 + MaxEVMDelegationConsentBlocks}}}
	if err := ok.Validate(); err != nil {
		t.Fatalf("message-shaped window and consent refused: %v", err)
	}
	for name, mod := range map[string]func(*GenesisEVMWindow){
		"perpetual":           func(w *GenesisEVMWindow) { w.Window.ExpiryHeight = ^uint64(0) },
		"too long":            func(w *GenesisEVMWindow) { w.Window.ExpiryHeight = w.Window.OpenedHeight + MaxEVMWindowBlocks + 1 },
		"expires before open": func(w *GenesisEVMWindow) { w.Window.ExpiryHeight = w.Window.OpenedHeight - 1 },
		"no transactions":     func(w *GenesisEVMWindow) { w.Window.MaxTxs, w.Window.UsedTxs = 0, 0 },
		"too many txs":        func(w *GenesisEVMWindow) { w.Window.MaxTxs = MaxEVMWindowTxs + 1 },
		"used above max txs":  func(w *GenesisEVMWindow) { w.Window.MaxTxs, w.Window.UsedTxs = 2, 3 },
		"zero value": func(w *GenesisEVMWindow) {
			w.Window.MaxValue, w.Window.UsedValue = sdkmath.ZeroInt(), sdkmath.ZeroInt()
		},
		"used above value": func(w *GenesisEVMWindow) { w.Window.UsedValue = sdkmath.NewInt(1_001) },
		"negative used":    func(w *GenesisEVMWindow) { w.Window.UsedValue = sdkmath.NewInt(-1) },
		"too many targets": func(w *GenesisEVMWindow) {
			for i := 0; i <= MaxEVMWindowTargets; i++ {
				w.Window.AllowedTargets = append(w.Window.AllowedTargets, "0x0000000000000000000000000000000000000001")
			}
		},
	} {
		gs := DefaultGenesisState()
		w := okEVMWindow(addr)
		mod(&w)
		gs.EVMWindows = []GenesisEVMWindow{w}
		if err := gs.Validate(); err == nil {
			t.Errorf("window %s: accepted", name)
		}
	}
	for name, c := range map[string]EVMDelegationConsent{
		"perpetual":      {GrantedHeight: 5, ExpiryHeight: ^uint64(0)},
		"too long":       {GrantedHeight: 5, ExpiryHeight: 6 + MaxEVMDelegationConsentBlocks},
		"expires before": {GrantedHeight: 5, ExpiryHeight: 4},
	} {
		c.Delegate = ok.EVMDelegationConsents[0].Consent.Delegate
		gs := DefaultGenesisState()
		gs.EVMDelegationConsents = []GenesisEVMDelegationConsent{{Address: addr, Consent: c}}
		if err := gs.Validate(); err == nil {
			t.Errorf("consent %s: accepted", name)
		}
	}
}

// possession_proven is refused on a record that holds no post-quantum key.
func TestGenesisPossessionFlagNeedsAKey(t *testing.T) {
	addr := sdk.AccAddress(bytes.Repeat([]byte{0x32}, 20)).String()
	keyed := PQCAccountInfo{Address: addr, PublicKey: bytes.Repeat([]byte{9}, 2592), AlgorithmID: AlgorithmDilithium5,
		KeyType: KeyTypeHybrid, PossessionProven: true}
	gs := DefaultGenesisState()
	gs.Accounts = []PQCAccountInfo{keyed}
	if err := gs.Validate(); err != nil {
		t.Fatalf("proven keyed record refused: %v", err)
	}
	for name, a := range map[string]PQCAccountInfo{
		"classical_only": {Address: addr, AlgorithmID: AlgorithmDilithium5, KeyType: KeyTypeClassicalOnly, PossessionProven: true},
		"classical_only with a stale key": {Address: addr, PublicKey: keyed.PublicKey, AlgorithmID: AlgorithmDilithium5,
			KeyType: KeyTypeClassicalOnly, PossessionProven: true},
	} {
		gs := DefaultGenesisState()
		gs.Accounts = []PQCAccountInfo{a}
		if err := gs.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
		a.PossessionProven = false
		gs.Accounts = []PQCAccountInfo{a}
		if err := gs.Validate(); err != nil {
			t.Errorf("%s without the flag refused: %v", name, err)
		}
	}
}
