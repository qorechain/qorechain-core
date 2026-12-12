package ffi

import (
	"testing"

	qpqc "github.com/qorechain/qorechain-pqc/go"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// An ML-DSA-87 signature over the empty message (FIPS 204 allows it) is
// produced by the standards library; VerifyEmptyMessage, the path the
// pqcVerify precompile takes for an empty message from its switch, accepts it
// and refuses a wrong key or a tampered signature. Verify itself keeps its
// historical answer (the library is handed no message buffer and refuses).
func TestEmptyMessageSignatureVerifies(t *testing.T) {
	c := NewFFIClient()
	pub, sk, err := qpqc.MLDSA87.Keygen()
	if err != nil {
		t.Fatal(err)
	}
	sig, err := qpqc.MLDSA87.Sign(sk, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !qpqc.MLDSA87.Verify(pub, nil, sig) {
		t.Fatal("reference library refuses its own empty-message signature")
	}
	if ok, err := c.Verify(types.AlgorithmDilithium5, pub, nil, sig); ok || err == nil {
		t.Fatalf("Verify changed its historical answer for an empty message: ok=%v err=%v", ok, err)
	}
	ok, err := c.VerifyEmptyMessage(types.AlgorithmDilithium5, pub, sig)
	if err != nil || !ok {
		t.Fatalf("empty-message signature refused: ok=%v err=%v", ok, err)
	}
	bad := append([]byte(nil), sig...)
	bad[10] ^= 1
	if ok, _ := c.VerifyEmptyMessage(types.AlgorithmDilithium5, pub, bad); ok {
		t.Fatal("tampered empty-message signature accepted")
	}
	other, _, _ := qpqc.MLDSA87.Keygen()
	if ok, _ := c.VerifyEmptyMessage(types.AlgorithmDilithium5, other, sig); ok {
		t.Fatal("empty-message signature accepted under another key")
	}
	// A signature over a non-empty message does not verify as one over the
	// empty message.
	sig2, _ := qpqc.MLDSA87.Sign(sk, []byte{0})
	if ok, _ := c.VerifyEmptyMessage(types.AlgorithmDilithium5, pub, sig2); ok {
		t.Fatal("signature over [0] accepted for the empty message")
	}
}
