package types

import (
	"testing"

	sdkmath "cosmossdk.io/math"
)

// svm-solana-carrier-base-fee: the base fee per signature is the price of
// SolanaCarrierGasPerSignature gas at the fee rate, rounded up, at least
// Solana's 5,000 lamports.
func TestSolanaLamportsPerSignatureAt(t *testing.T) {
	for _, c := range []struct {
		price string
		want  uint64
	}{
		{"0.1", 45_000_000},
		{"0.000000000000000001", SolanaLamportsPerSignature},
		{"0.0000123", 5_535},
		{"0", SolanaLamportsPerSignature},
		{"-1", SolanaLamportsPerSignature},
	} {
		if got := SolanaLamportsPerSignatureAt(sdkmath.LegacyMustNewDecFromStr(c.price)); got != c.want {
			t.Fatalf("%s: %d, want %d", c.price, got, c.want)
		}
	}
	if SolanaLamportsPerSignatureAt(sdkmath.LegacyDec{}) != SolanaLamportsPerSignature {
		t.Fatal("nil price")
	}
	if SolanaLamportsPerSignatureAt(sdkmath.LegacyMustNewDecFromStr("1000000000000000")) != ^uint64(0) {
		t.Fatal("saturation")
	}
	tx := &SolanaTransaction{Signatures: make([][SolanaSignatureLen]byte, 2)}
	if tx.FeeAt(45_000_000) != 90_000_000 || tx.FeeAt(SolanaLamportsPerSignature) != tx.Fee() || tx.FeeAt(^uint64(0)) != ^uint64(0) {
		t.Fatal("FeeAt")
	}
	if tx.TotalFeeWithBase(^uint64(0), SolanaComputeBudget{PriorityFee: 1}) != ^uint64(0) {
		t.Fatal("TotalFeeWithBase saturation")
	}
}
