package ffi

import (
	"testing"

	"github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	"github.com/cosmos/cosmos-sdk/crypto/keys/secp256k1"
)

func benchKeyMsg(b *testing.B) (*FFIClient, []byte, []byte, []byte) {
	c := NewFFIClient()
	pub, priv, err := c.DilithiumKeygen()
	if err != nil {
		b.Fatalf("keygen: %v", err)
	}
	msg := []byte("qorechain pqc throughput benchmark message payload")
	return c, pub, priv, msg
}

func BenchmarkDilithiumKeygen(b *testing.B) {
	c := NewFFIClient()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := c.DilithiumKeygen(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDilithiumSign(b *testing.B) {
	c, _, priv, msg := benchKeyMsg(b)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.DilithiumSign(priv, msg); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDilithiumVerify(b *testing.B) {
	c, pub, priv, msg := benchKeyMsg(b)
	sig, err := c.DilithiumSign(priv, msg)
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ok, err := c.DilithiumVerify(pub, msg, sig)
		if err != nil || !ok {
			b.Fatalf("verify ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkPQCVerifyAlgorithmAware(b *testing.B) {
	c, pub, priv, msg := benchKeyMsg(b)
	sig, err := c.DilithiumSign(priv, msg)
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ok, err := c.Verify(1, pub, msg, sig)
		if err != nil || !ok {
			b.Fatalf("verify ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkSecp256k1VerifyReference(b *testing.B) {
	sk := secp256k1.GenPrivKey()
	msg := []byte("qorechain pqc throughput benchmark message payload")
	sig, err := sk.Sign(msg)
	if err != nil {
		b.Fatal(err)
	}
	pk := sk.PubKey()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !pk.VerifySignature(msg, sig) {
			b.Fatal("secp256k1 verify failed")
		}
	}
}

func BenchmarkEd25519VerifyReference(b *testing.B) {
	sk := ed25519.GenPrivKey()
	msg := []byte("qorechain pqc throughput benchmark message payload")
	sig, err := sk.Sign(msg)
	if err != nil {
		b.Fatal(err)
	}
	pk := sk.PubKey()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !pk.VerifySignature(msg, sig) {
			b.Fatal("ed25519 verify failed")
		}
	}
}

// BenchmarkPQCVerifyTxSizedMessage verifies over a message the size of a
// hybrid bank send's sign bytes (about 1 KiB with the fee, memo and signer
// info), through Verify, the call every ante and handler site makes.
func BenchmarkPQCVerifyTxSizedMessage(b *testing.B) {
	c, pub, priv, _ := benchKeyMsg(b)
	msg := make([]byte, 1024)
	for i := range msg {
		msg[i] = byte(i)
	}
	sig, err := c.DilithiumSign(priv, msg)
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ok, err := c.Verify(1, pub, msg, sig)
		if err != nil || !ok {
			b.Fatalf("verify ok=%v err=%v", ok, err)
		}
	}
}

func BenchmarkMLKEMKeygen(b *testing.B) {
	c := NewFFIClient()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := c.MLKEMKeygen(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMLKEMEncapsulate(b *testing.B) {
	c := NewFFIClient()
	pub, _, err := c.MLKEMKeygen()
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := c.MLKEMEncapsulate(pub); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMLKEMDecapsulate(b *testing.B) {
	c := NewFFIClient()
	pub, priv, err := c.MLKEMKeygen()
	if err != nil {
		b.Fatal(err)
	}
	ct, _, err := c.MLKEMEncapsulate(pub)
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.MLKEMDecapsulate(priv, ct); err != nil {
			b.Fatal(err)
		}
	}
}
