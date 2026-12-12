package types

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"testing"

	svmtypes "github.com/qorechain/qorechain-core/x/svm/types"
)

// The svm_key_proof test vector the SDKs and the wallet adapter test against
// (the svm_key_proof test vector). Pinned: a change here is
// a change of the wire rule.
const (
	VectorKeyProofChainID = "qorechain-diana"
	// 20 bytes of 0x11, bech32 prefix qor.
	VectorKeyProofSender = "qor1zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg34kqp8d"
	// ed25519 seed 0x01 0x02 ... 0x20.
	VectorKeyProofPubkeyHex    = "79b5562e8fe654f94078b112e8a98ba7901f853ae695bed7e0e3910bad049664"
	VectorKeyProofPubkeyBase58 = "9C6hybhQ6Aycep9jaUnP6uL9ZYvDjUp1aSkFWPUFJtpj"
	VectorKeyProofMessage      = "qorechain-svm-window-key-v1|qorechain-diana|qor1zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg34kqp8d|9C6hybhQ6Aycep9jaUnP6uL9ZYvDjUp1aSkFWPUFJtpj"
	VectorKeyProofMessageHex   = "716f7265636861696e2d73766d2d77696e646f772d6b65792d76317c716f7265636861696e2d6469616e617c716f72317a7967337a7967337a7967337a7967337a7967337a7967337a7967337a796733346b717038647c3943366879626851364179636570396a61556e5036754c395a5976446a55703161536b46575055464a74706a"
	VectorKeyProofSignatureHex = "786b449dcd4b85c2225819c9ac993fbe97a2cfdce7f9ffba07e6895fad0b9b8d3a0634aae5b21d28d366590b3858c7085c8c856a90770fd919ee1bff728b0801"
)

func VectorKeyProofSeed() []byte {
	seed := make([]byte, ed25519.SeedSize)
	for i := range seed {
		seed[i] = byte(i + 1)
	}
	return seed
}

func TestSVMWindowKeyProofVector(t *testing.T) {
	if VectorKeyProofChainIDForApp != VectorKeyProofChainID || VectorKeyProofSenderForApp != VectorKeyProofSender ||
		VectorKeyProofPubkeyHexForApp != VectorKeyProofPubkeyHex || VectorKeyProofSignatureHexForApp != VectorKeyProofSignatureHex {
		t.Fatal("the exported vector differs from the pinned one")
	}
	priv := ed25519.NewKeyFromSeed(VectorKeyProofSeed())
	var pk [32]byte
	copy(pk[:], priv.Public().(ed25519.PublicKey))
	if hex.EncodeToString(pk[:]) != VectorKeyProofPubkeyHex || svmtypes.Base58Encode(pk) != VectorKeyProofPubkeyBase58 {
		t.Fatalf("public key %x / %s", pk, svmtypes.Base58Encode(pk))
	}
	msg := SVMWindowKeyProofSignBytes(VectorKeyProofChainID, VectorKeyProofSender, pk, 0)
	if string(msg) != VectorKeyProofMessage || hex.EncodeToString(msg) != VectorKeyProofMessageHex {
		t.Fatalf("message %q", msg)
	}
	sig, _ := hex.DecodeString(VectorKeyProofSignatureHex)
	if !bytes.Equal(ed25519.Sign(priv, msg), sig) || !ed25519.Verify(pk[:], msg, sig) {
		t.Fatal("signature does not match the vector")
	}
}

// Vectors past the first window. A key's window-proof nonce N
// (Query/SVMWindowKeyProof) is appended as "|" + decimal(N) for N > 0; N = 0
// is the message above unchanged. Published in SVM-E2E.md "svm_key_proof test
// vector" for the SDKs.
func TestSVMWindowKeyProofVectorNonces(t *testing.T) {
	priv := ed25519.NewKeyFromSeed(VectorKeyProofSeed())
	var pk [32]byte
	copy(pk[:], priv.Public().(ed25519.PublicKey))
	for _, v := range []struct {
		nonce  uint64
		msgLen int
		tail   string
		sigHex string
	}{
		{0, 131, "", VectorKeyProofSignatureHex},
		{1, 133, "|1", "73cbac750db584e0d58e112c79e176e2b74ce3bab4553ceb004585e8cdac2a0eff59d609362be8dd12831cf697fd488085ff1f842196e4c274e72ea12e122403"},
		{18446744073709551615, 152, "|18446744073709551615", "2a57b1f03459ca3d57ee285df9bdde96869a5e15b330c6e3166895ab3a5164b13d7d23faaeafc28bf7eb11e92dae99fb952bb24e0e88bf3d71358852ac3a480d"},
	} {
		msg := SVMWindowKeyProofSignBytes(VectorKeyProofChainID, VectorKeyProofSender, pk, v.nonce)
		if string(msg) != VectorKeyProofMessage+v.tail || len(msg) != v.msgLen {
			t.Fatalf("nonce %d: message %q (%d bytes)", v.nonce, msg, len(msg))
		}
		sig, _ := hex.DecodeString(v.sigHex)
		if !bytes.Equal(ed25519.Sign(priv, msg), sig) || !ed25519.Verify(pk[:], msg, sig) {
			t.Fatalf("nonce %d: signature does not match the vector", v.nonce)
		}
		// A proof for one nonce never verifies for another.
		other := SVMWindowKeyProofSignBytes(VectorKeyProofChainID, VectorKeyProofSender, pk, v.nonce+1)
		if ed25519.Verify(pk[:], other, sig) {
			t.Fatalf("nonce %d: the proof also verifies for nonce %d", v.nonce, v.nonce+1)
		}
	}
}
