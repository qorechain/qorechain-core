package types

import (
	"crypto/ed25519"
	"strings"
	"testing"

	sdkmath "cosmossdk.io/math"
)

// The on-behalf budget of an SVM window (v3.2.9, svm-execute-on-behalf-window):
// bounds on the request, and the window's own accounting.
func TestSVMWindowOnBehalfBudget(t *testing.T) {
	seed := make([]byte, ed25519.SeedSize)
	seed[0] = 9
	pk := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	base := MsgOpenSVMWindow{Sender: "x", SVMPubkey: pk, Blocks: 10, MaxTxs: 1, MaxValue: sdkmath.NewInt(1)}
	if err := base.Validate(); err != nil {
		t.Fatalf("no on-behalf budget (the default): %v", err)
	}
	for name, c := range map[string]struct {
		txs   uint64
		value sdkmath.Int
		want  string
	}{
		"too many":          {MaxEVMWindowTxs + 1, sdkmath.ZeroInt(), "on_behalf_max_txs"},
		"negative value":    {1, sdkmath.NewInt(-1), "negative"},
		"value without txs": {0, sdkmath.NewInt(5), "needs on_behalf_max_txs"},
	} {
		m := base
		v := c.value
		m.OnBehalfMaxTxs, m.OnBehalfMaxValue = c.txs, &v
		if err := m.Validate(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	ok := base
	hundred := sdkmath.NewInt(100)
	ok.OnBehalfMaxTxs, ok.OnBehalfMaxValue = 3, &hundred
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}

	max, used := sdkmath.NewInt(100), sdkmath.NewInt(60)
	w := SVMAuthWindow{ExpiryHeight: 50, OnBehalfMaxTxs: 2, OnBehalfUsedTxs: 1, OnBehalfMaxValue: &max, OnBehalfUsedValue: &used}
	if !w.OnBehalfAdmits(50) || w.OnBehalfAdmits(51) {
		t.Fatal("expiry")
	}
	if !w.OnBehalfCanSpend(10, sdkmath.NewInt(40)) || w.OnBehalfCanSpend(10, sdkmath.NewInt(41)) {
		t.Fatal("value bound")
	}
	w.OnBehalfUsedTxs = 2
	if w.OnBehalfAdmits(10) {
		t.Fatal("count bound")
	}
	if (SVMAuthWindow{ExpiryHeight: 50}).OnBehalfAdmits(1) {
		t.Fatal("a window with no on-behalf budget admitted an execution")
	}
	scoped := SVMAuthWindow{AllowedPrograms: []string{"TokenkegQfeZyiNwAJbNbGKPFXCWuBvf9Ss623VQ5DA"}}
	var tok [32]byte
	if scoped.ExplicitlyAllowsProgram(tok) || (SVMAuthWindow{}).ExplicitlyAllowsProgram(tok) {
		t.Fatal("explicit scope")
	}
}

// The on-behalf budget's wire numbers are 8 and 9: field 7 of
// MsgOpenSVMWindow is svm_key_proof (announced to the
// SDK with a test vector), so these must never take it. Unset, neither field
// is encoded: a window without an on-behalf budget encodes byte for byte as
// before the fields existed.
func TestSVMWindowOnBehalfWireNumbers(t *testing.T) {
	seven := sdkmath.NewInt(7)
	m := MsgOpenSVMWindow{OnBehalfMaxTxs: 3, OnBehalfMaxValue: &seven}
	bz, err := m.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	// field 5 (max_value, non-nullable) "0", field 8 varint 3, field 9 "7".
	want := []byte{0x2a, 0x01, '0', 0x40, 0x03, 0x4a, 0x01, '7'}
	if string(bz) != string(want) {
		t.Fatalf("encoding %x, want %x", bz, want)
	}
	// Unset: only the pre-existing fields, exactly.
	seed := make([]byte, ed25519.SeedSize)
	pk := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	plain := MsgOpenSVMWindow{Sender: "qor1x", SVMPubkey: pk, Blocks: 10, MaxTxs: 2, MaxValue: sdkmath.NewInt(5),
		AllowedPrograms: []string{"11111111111111111111111111111111"}}
	got, err := plain.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	exp := []byte{0x0a, 0x05}
	exp = append(exp, "qor1x"...)
	exp = append(exp, 0x12, 0x20)
	exp = append(exp, pk...)
	exp = append(exp, 0x18, 0x0a, 0x20, 0x02, 0x2a, 0x01, '5', 0x32, 0x20)
	exp = append(exp, "11111111111111111111111111111111"...)
	if string(got) != string(exp) {
		t.Fatalf("a window without an on-behalf budget encodes %x, want the pre-budget %x", got, exp)
	}
	var back MsgOpenSVMWindow
	if err := back.Unmarshal(got); err != nil || back.OnBehalfMaxValue != nil || back.OnBehalfMaxTxs != 0 {
		t.Fatalf("round trip: %v %+v", err, back)
	}
}
