package types

import (
	"testing"

	sdkmath "cosmossdk.io/math"
)

func TestSolanaSurchargeRules(t *testing.T) {
	rate := sdkmath.LegacyNewDecWithPrec(1, 1)
	// The limit binds when it is within the margin of the gas used.
	if g := SolanaSurchargeGas(1_000_000, 900_000); g != 1_000_000 {
		t.Fatal(g)
	}
	// An inflated limit is cut to 5/4 used + 50,000.
	if g := SolanaSurchargeGas(50_000_000, 4_000_000); g != 5_050_000 {
		t.Fatal(g)
	}
	if SolanaSurchargeGas(^uint64(0), ^uint64(0)-1) != ^uint64(0) {
		t.Fatal("saturation")
	}
	h := SolanaHold{Hold: 600_000, Base: 45_000, Acts: [32]byte{7}, Window: []byte{1, 2}}
	if d, ok := DecodeSolanaHold(EncodeSolanaHold(h)); !ok || d.Hold != h.Hold || d.Base != h.Base || d.Acts != h.Acts || string(d.Window) != string(h.Window) {
		t.Fatal("hold round trip")
	}
	// Used 4.6M of a 5M limit: charged the limit (inside 5/4 used + margin).
	due, refund := SolanaSurchargeSettle(h, 5_000_000, 4_600_000, rate)
	if due != 455_000 || refund != 145_000 {
		t.Fatal(due, refund)
	}
	// Used much less than the limit: the excess goes back.
	due, refund = SolanaSurchargeSettle(h, 6_450_000, 1_000_000, rate)
	if due != 130_000-45_000 || refund != 600_000-85_000 {
		t.Fatal(due, refund)
	}
	// The base already paid more: nothing due, all back.
	due, refund = SolanaSurchargeSettle(SolanaHold{Hold: 10, Base: 1_000_000}, 450_000, 400_000, rate)
	if due != 0 || refund != 10 {
		t.Fatal(due, refund)
	}
	if GasFeeUqor(450_001, rate) != 45_001 || GasFeeUqor(1, sdkmath.LegacyZeroDec()) != 0 || LamportsOfUqor(^uint64(0)) != ^uint64(0) {
		t.Fatal("fees")
	}
}

// svm-solana-signed-carrier-bound: the payer pays max(base, carrier need),
// never more than the fee it signed, compared in whole uqor as the relayer
// receives it.
func TestSolanaSignedCarrierCharge(t *testing.T) {
	ceil := LamportsToUqorCeil
	trunc := func(l uint64) uint64 { return l / LamportsPerUqor }
	const base = 45_000_000 // 45,000 uqor at 0.1 uqor/gas, one signature
	for _, c := range []struct {
		name         string
		signed, need uint64
		fu           func(uint64) uint64
		charge       uint64
		ok           bool
	}{
		{"no ComputeBudget, carrier within the base fee", base, 40_000, ceil, base, true},
		{"carrier exactly the base fee", base, 45_000, ceil, base, true},
		{"no ComputeBudget, carrier above the base fee: refused", base, 45_001, ceil, 0, false},
		{"zero need (no carrier terms)", base, 0, ceil, base, true},
		{"generous price: only the carrier is charged", base + 5_000_000_000, 600_000, ceil, 600_000_000, true},
		{"price exactly the carrier", 600_000_000, 600_000, ceil, 600_000_000, true},
		{"one lamport short of the carrier, rounded up to it", 599_999_001, 600_000, ceil, 599_999_001, true},
		{"one uqor short: refused", 599_000_000, 600_000, ceil, 0, false},
		{"without round-up the signed fee must reach the carrier", 599_999_999, 600_000, trunc, 0, false},
		{"without round-up, exact", 600_000_000, 600_000, trunc, 600_000_000, true},
		{"5 QOR carrier, 0.1 QOR signed: refused", base + 55_000_000, 5_000_000, ceil, 0, false},
		{"saturated need", ^uint64(0), ^uint64(0), ceil, 0, false},
		{"signed below base (never): refused", base - 1, 50_000, ceil, 0, false},
	} {
		charge, ok := SolanaSignedCarrierCharge(base, c.signed, c.need, c.fu)
		if charge != c.charge || ok != c.ok {
			t.Fatalf("%s: charge %d ok %v, want %d %v", c.name, charge, ok, c.charge, c.ok)
		}
		if ok && (charge > c.signed || c.fu(charge) < c.need || charge < base) {
			t.Fatalf("%s: charge %d outside [base, signed] or below the need", c.name, charge)
		}
	}
}

func TestSolanaSignedBoundCarrierGas(t *testing.T) {
	if g := SolanaSignedBoundCarrierGas(200_000, 450_000); g != 450_000 {
		t.Fatal(g)
	}
	if g := SolanaSignedBoundCarrierGas(4_000_000, 450_000); g != 4_400_000+SolanaCarrierOverheadGas {
		t.Fatal(g)
	}
	if g := SolanaSignedBoundCarrierGas(^uint64(0)-1, 450_000); g != ^uint64(0) {
		t.Fatal(g)
	}
}
