package types

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"filippo.io/edwards25519"
)

func mustHex32(t *testing.T, s string) (a [32]byte) {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != 32 {
		t.Fatalf("bad hex %q", s)
	}
	copy(a[:], b)
	return a
}

func TestIsSolanaSignerKey_RealKeys(t *testing.T) {
	for i := 0; i < 64; i++ {
		seed := sha256.Sum256([]byte{byte(i)})
		var pk [32]byte
		copy(pk[:], ed25519.NewKeyFromSeed(seed[:]).Public().(ed25519.PublicKey))
		if !IsSolanaSignerKey(pk) {
			t.Fatalf("a real ed25519 public key was refused: %x", pk)
		}
	}
}

// Every point of small order: anyone can forge a signature that
// crypto/ed25519.Verify accepts for these, so none of them is a signer key.
func TestIsSolanaSignerKey_SmallOrderRefused(t *testing.T) {
	for _, s := range []string{
		"0100000000000000000000000000000000000000000000000000000000000000", // identity
		"ecffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff7f", // order 2
		"0000000000000000000000000000000000000000000000000000000000000000", // order 4
		"0000000000000000000000000000000000000000000000000000000000000080", // order 4
		"26e8958fc2b227b045c3f489f2ef98f0d5dfac05d3c63339b13802886d53fc05", // order 8
		"26e8958fc2b227b045c3f489f2ef98f0d5dfac05d3c63339b13802886d53fc85", // order 8
		"c7176a703d4dd84fba3c0b760d10670f2a2053fa2c39ccc64ec7fd7792ac037a", // order 8
		"c7176a703d4dd84fba3c0b760d10670f2a2053fa2c39ccc64ec7fd7792ac03fa", // order 8
	} {
		a := mustHex32(t, s)
		if IsSolanaSignerKey(a) {
			t.Fatalf("small-order point %s accepted as a signer key", s)
		}
	}
	// And the forgery is real: for the identity key, R = [r]B with S = r
	// verifies for every message under the plain RFC 8032 check.
	id := mustHex32(t, "0100000000000000000000000000000000000000000000000000000000000000")
	var rb [64]byte
	rb[0] = 7
	r, _ := edwards25519.NewScalar().SetUniformBytes(rb[:])
	sig := append(new(edwards25519.Point).ScalarBaseMult(r).Bytes(), r.Bytes()...)
	if !ed25519.Verify(id[:], []byte("any message at all"), sig) {
		t.Fatal("expected the plain check to accept a forged signature for the identity key")
	}
}

// Non-canonical encodings (y >= p, or a set sign bit with x = 0) are refused
// even when the point they decode to is a valid key, so one key has one
// address.
func TestIsSolanaSignerKey_NonCanonicalRefused(t *testing.T) {
	// p = 2^255 - 19, little endian: ed ff .. ff 7f. p + y0 for small y0.
	found := 0
	for y0 := 0; y0 < 19; y0++ {
		var a [32]byte
		for i := range a {
			a[i] = 0xff
		}
		a[31] = 0x7f
		a[0] = byte(0xed + y0)
		if _, err := new(edwards25519.Point).SetBytes(a[:]); err != nil {
			continue
		}
		found++
		if IsSolanaSignerKey(a) {
			t.Fatalf("non-canonical encoding %x accepted", a)
		}
	}
	if found == 0 {
		t.Fatal("no non-canonical encoding decoded; the test checks nothing")
	}
}

// Off-curve addresses (every PDA) are refused.
func TestIsSolanaSignerKey_OffCurveRefused(t *testing.T) {
	off := 0
	for i := 0; i < 64; i++ {
		a := sha256.Sum256([]byte{0x50, 0x44, 0x41, byte(i)})
		if _, err := new(edwards25519.Point).SetBytes(a[:]); err == nil {
			continue
		}
		off++
		if IsSolanaSignerKey(a) {
			t.Fatalf("off-curve address %x accepted", a)
		}
	}
	if off == 0 {
		t.Fatal("no off-curve sample")
	}
}

// A key with a small-order component added is still controlled only by the
// holder of the prime-order part's secret: nobody else can sign for it.
func TestIsSolanaSignerKey_MixedOrderIsAKey(t *testing.T) {
	seed := sha256.Sum256([]byte("mixed"))
	pub := ed25519.NewKeyFromSeed(seed[:]).Public().(ed25519.PublicKey)
	p, _ := new(edwards25519.Point).SetBytes(pub)
	torBytes := mustHex32(t, "ecffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff7f")
	tor, _ := new(edwards25519.Point).SetBytes(torBytes[:])
	var a [32]byte
	copy(a[:], new(edwards25519.Point).Add(p, tor).Bytes())
	if !IsSolanaSignerKey(a) {
		t.Fatal("a mixed-order point is not small-order and must count as a key")
	}
}
