package keeper

import (
	"testing"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// ML-KEM-1024 ships as Active with Category "kem" and SignatureSize 0. It is a key
// encapsulation mechanism and cannot sign. Registering it as an authentication key
// left an account permanently unable to transact under the PQC-required posture,
// with no recovery: migrate and rotate both require a verification against the key
// already on file, which that key can never satisfy.
func TestAssertSigningAlgorithm_RejectsKEM(t *testing.T) {
	kem := types.DefaultMLKEM1024Info()
	if kem.Category != types.CategoryKEM {
		t.Fatalf("expected ML-KEM to be categorised as a KEM, got %q", kem.Category)
	}
	if err := assertSigningAlgorithm(kem); err == nil {
		t.Fatal("a key-encapsulation algorithm was accepted as a signing key: " +
			"registering it would brick the account permanently")
	}
}

func TestAssertSigningAlgorithm_AcceptsDilithium(t *testing.T) {
	sig := types.DefaultDilithium5Info()
	if err := assertSigningAlgorithm(sig); err != nil {
		t.Fatalf("the chain's own signing algorithm was rejected: %v", err)
	}
}

// A registry entry that claims to sign but carries no signature size cannot
// actually sign, so the size is checked as well as the category.
func TestAssertSigningAlgorithm_RejectsZeroSignatureSize(t *testing.T) {
	broken := types.AlgorithmInfo{
		Name:          "claims-to-sign",
		Category:      types.CategorySignature,
		SignatureSize: 0,
	}
	if err := assertSigningAlgorithm(broken); err == nil {
		t.Fatal("an algorithm declaring no signature size was accepted as a signer")
	}
}
