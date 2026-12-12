package ffi

import (
	"math/rand"
	"testing"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// PQC-02: random lengths and contents through every call that takes caller
// sized input. Wrong lengths are refused before the library, the library
// itself refuses the same inputs (so the check changes no verdict), and
// nothing crashes.
func TestFFIRandomLengthsAreRefusedAndNeverCrash(t *testing.T) {
	c := NewFFIClient()
	t.Logf("library: %s", LibraryPath())
	pub, priv, err := c.Keygen(types.AlgorithmDilithium5)
	if err != nil {
		t.Fatal(err)
	}
	msg := []byte("pqc-02 fuzz message")
	good, err := c.Sign(types.AlgorithmDilithium5, priv, msg)
	if err != nil {
		t.Fatal(err)
	}

	r := rand.New(rand.NewSource(2026_10_25))
	lens := []int{0, 1, 31, 32, 1567, 1568, 1569, 2591, 2592, 2593, 3168, 4626, 4627, 4628, 4896, 8192, 100000}
	pick := func() int {
		if r.Intn(4) == 0 {
			return r.Intn(10000)
		}
		return lens[r.Intn(len(lens))]
	}
	random := func(n int) []byte { b := make([]byte, n); r.Read(b); return b }

	for i := 0; i < 400; i++ {
		pk, sig := random(pick()), random(pick())
		if i%4 == 0 {
			pk = pub
		}
		if i%6 == 0 {
			sig = append([]byte(nil), good...)
			sig[r.Intn(len(sig))] ^= byte(1 + r.Intn(255))
		}
		algo := []types.AlgorithmID{0, types.AlgorithmDilithium5, types.AlgorithmMLKEM1024, 3, 1 << 31}[r.Intn(5)]
		exact := algo == types.AlgorithmDilithium5 && len(pk) == DilithiumPubkeySize && len(sig) == DilithiumSigSize

		ok, err := c.Verify(algo, pk, msg, sig)
		if ok {
			t.Fatalf("round %d: a random or altered signature verified (algo %d, pk %d, sig %d)", i, algo, len(pk), len(sig))
		}
		if !exact && err == nil {
			t.Fatalf("round %d: algo %d pk %d sig %d was not refused", i, algo, len(pk), len(sig))
		}
		// The library on its own gives the same classification.
		if len(pk) > 0 && len(sig) > 0 {
			okRaw, errRaw := c.verifyUnchecked(algo, pk, msg, sig)
			if okRaw != ok || (errRaw == nil) != (err == nil) {
				t.Fatalf("round %d: checked (%v, %v) and library (%v, %v) differ", i, ok, err, okRaw, errRaw)
			}
		}

		ok, err = c.DilithiumVerify(pk, msg, sig)
		if ok || (err == nil && !(len(pk) == DilithiumPubkeySize && len(sig) == DilithiumSigSize)) {
			t.Fatalf("round %d: DilithiumVerify pk %d sig %d: %v %v", i, len(pk), len(sig), ok, err)
		}

		if len(sig) != DilithiumPrivkeySize {
			if _, err := c.Sign(types.AlgorithmDilithium5, sig, msg); err == nil {
				t.Fatalf("round %d: signed with a %d-byte key", i, len(sig))
			}
			if _, err := c.DilithiumSign(sig, msg); err == nil {
				t.Fatalf("round %d: DilithiumSign with a %d-byte key", i, len(sig))
			}
		}
		if len(pk) != MLKEMPubkeySize {
			if _, _, err := c.MLKEMEncapsulate(pk); err == nil {
				t.Fatalf("round %d: encapsulated to a %d-byte key", i, len(pk))
			}
		} else if _, _, err := c.MLKEMEncapsulate(pk); err != nil {
			// A random 1568-byte key may or may not decode; either way no crash.
			_ = err
		}
		if len(sig) != MLKEMPrivkeySize || len(pk) != MLKEMCiphertextSize {
			if _, err := c.MLKEMDecapsulate(sig, pk); err == nil {
				t.Fatalf("round %d: decapsulated with key %d ciphertext %d", i, len(sig), len(pk))
			}
		}
	}

	// The valid case is unchanged.
	if ok, err := c.Verify(types.AlgorithmDilithium5, pub, msg, good); !ok || err != nil {
		t.Fatalf("a valid signature: %v %v", ok, err)
	}
}

// Fuzz target for `go test -fuzz`: whatever the lengths and contents,
// Verify returns, and only a correct-size input can reach the library.
func FuzzFFIVerify(f *testing.F) {
	c := NewFFIClient()
	f.Add([]byte{1}, []byte{2}, []byte("m"), uint32(1))
	f.Add(make([]byte, DilithiumPubkeySize), make([]byte, DilithiumSigSize), []byte("m"), uint32(1))
	f.Fuzz(func(t *testing.T, pk, sig, msg []byte, algo uint32) {
		ok, err := c.Verify(types.AlgorithmID(algo), pk, msg, sig)
		if ok {
			t.Fatalf("fuzzed input verified")
		}
		if err == nil && (len(pk) != DilithiumPubkeySize || len(sig) != DilithiumSigSize) {
			t.Fatalf("pk %d sig %d not refused", len(pk), len(sig))
		}
	})
}
