package ffi

// KAT regression guard against the stale-dylib bug: the chain's PQC FFI MUST
// accept the shared FIPS-204 ML-DSA-87 test vector (the same vector every
// qorechain-pqc language binding — including the JS @qorechain/pqc used by the
// wallet-adapter and @qorechain/chain-bridge — produces and verifies). A stale
// pre-standards libqorepqc.dylib rejects this vector, silently breaking every
// JS/wallet-signed PQC tx. Vector: vectors/ml-dsa-87.json case[0].
import (
	"encoding/hex"
	"testing"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

func TestFIPS204VectorInterop(t *testing.T) {
	pub, _ := hex.DecodeString(katPubKeyHex)
	msg, _ := hex.DecodeString(katMsgHex)
	sig, _ := hex.DecodeString(katSigHex)
	c := NewFFIClient()
	ok, err := c.Verify(types.AlgorithmID(1), pub, msg, sig)
	if err != nil {
		t.Fatalf("FFI verify error: %v", err)
	}
	if !ok {
		t.Fatal("chain PQC FFI rejected the shared FIPS-204 ML-DSA-87 vector — stale/non-standard libqorepqc.dylib (rebuild from pqc/ fips204 source)")
	}
}
