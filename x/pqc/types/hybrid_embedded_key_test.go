package types

import (
	"bytes"
	"testing"
)

func TestValidateEmbeddedKey(t *testing.T) {
	zero := make([]byte, 2592)
	copy(zero, bytes.Repeat([]byte{1}, 32))
	sig := PQCHybridSignature{AlgorithmID: AlgorithmDilithium5, PQCSignature: make([]byte, 4627), PQCPublicKey: zero}
	if err := sig.Validate(); err != nil {
		t.Fatalf("Validate itself must stay as it was (no height): %v", err)
	}
	if !ErrWeakPQCKey.Is(sig.ValidateEmbeddedKey()) {
		t.Fatal("degenerate embedded key not refused")
	}
	sig.PQCPublicKey = bytes.Repeat([]byte{2}, 2592)
	if err := sig.ValidateEmbeddedKey(); err != nil {
		t.Fatal(err)
	}
	sig.PQCPublicKey = nil
	if err := sig.ValidateEmbeddedKey(); err != nil {
		t.Fatal(err)
	}
}
