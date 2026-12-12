package types

import (
	"bytes"
	"crypto/ed25519"
	"strings"
	"testing"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	svmtypes "github.com/qorechain/qorechain-core/x/svm/types"
)

func genesisWindowKey(b byte) string {
	var pk [32]byte
	copy(pk[:], ed25519.NewKeyFromSeed(bytes.Repeat([]byte{b}, 32)).Public().(ed25519.PublicKey))
	return svmtypes.Base58Encode(pk)
}

func okSVMWindow(addr string, b byte) GenesisSVMWindow {
	return GenesisSVMWindow{Address: addr, Window: SVMAuthWindow{Pubkey: genesisWindowKey(b), OpenedHeight: 10, ExpiryHeight: 110,
		MaxTxs: 5, UsedTxs: 1, MaxValue: sdkmath.NewInt(100), UsedValue: sdkmath.NewInt(7)}}
}

// Genesis duplicate checks compare address bytes: the same account written in
// upper case (bech32 accepts it) is a duplicate.
func TestGenesisDuplicatesCompareAddressBytes(t *testing.T) {
	a := sdk.AccAddress(bytes.Repeat([]byte{0x21}, 20)).String()
	up := strings.ToUpper(a)
	gs := DefaultGenesisState()
	gs.SVMWindows = []GenesisSVMWindow{okSVMWindow(a, 1)}
	if err := gs.Validate(); err != nil {
		t.Fatalf("one window: %v", err)
	}
	gs.SVMWindows = []GenesisSVMWindow{okSVMWindow(a, 1), okSVMWindow(up, 2)}
	if err := gs.Validate(); err == nil {
		t.Fatal("the same account in upper case passed as a second SVM window")
	}
	gs = DefaultGenesisState()
	gs.Accounts = []PQCAccountInfo{
		{Address: a, KeyType: KeyTypeClassicalOnly, AlgorithmID: AlgorithmDilithium5},
		{Address: up, KeyType: KeyTypeClassicalOnly, AlgorithmID: AlgorithmDilithium5},
	}
	if err := gs.Validate(); err == nil {
		t.Fatal("the same PQC account in upper case passed twice")
	}
}

// Genesis SVM windows are checked as opening and using one is.
func TestGenesisSVMWindowValidated(t *testing.T) {
	a := sdk.AccAddress(bytes.Repeat([]byte{0x22}, 20)).String()
	long := sdk.AccAddress(bytes.Repeat([]byte{0x23}, 32)).String()
	var small [32]byte // the identity point: small order, anyone forges it
	small[0] = 1
	canonical, err := svmtypes.CanonicalCosmosToSVM(bytes.Repeat([]byte{0x22}, 20))
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*GenesisSVMWindow){
		"32-byte account":       func(w *GenesisSVMWindow) { w.Address = long },
		"small-order key":       func(w *GenesisSVMWindow) { w.Window.Pubkey = svmtypes.Base58Encode(small) },
		"native account image":  func(w *GenesisSVMWindow) { w.Window.Pubkey = svmtypes.Base58Encode(canonical) },
		"expiry before opening": func(w *GenesisSVMWindow) { w.Window.ExpiryHeight = 5 },
		"too long":              func(w *GenesisSVMWindow) { w.Window.ExpiryHeight = w.Window.OpenedHeight + MaxEVMWindowBlocks + 1 },
		"no transactions":       func(w *GenesisSVMWindow) { w.Window.MaxTxs = 0; w.Window.UsedTxs = 0 },
		"too many transactions": func(w *GenesisSVMWindow) { w.Window.MaxTxs = MaxEVMWindowTxs + 1 },
		"used above max txs":    func(w *GenesisSVMWindow) { w.Window.UsedTxs = 6 },
		"zero value bound":      func(w *GenesisSVMWindow) { w.Window.MaxValue = sdkmath.ZeroInt() },
		"used above value":      func(w *GenesisSVMWindow) { w.Window.UsedValue = sdkmath.NewInt(101) },
		"negative used value":   func(w *GenesisSVMWindow) { w.Window.UsedValue = sdkmath.NewInt(-1) },
		"repeated program": func(w *GenesisSVMWindow) {
			w.Window.AllowedPrograms = []string{genesisWindowKey(9), genesisWindowKey(9)}
		},
	} {
		w := okSVMWindow(a, 3)
		mutate(&w)
		gs := DefaultGenesisState()
		gs.SVMWindows = []GenesisSVMWindow{w}
		if err := gs.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
