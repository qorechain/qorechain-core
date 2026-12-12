package ffi

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"

	qpqc "github.com/qorechain/qorechain-pqc/go"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// selfTestClient is the part of PQCClient the start-up self-test exercises.
type selfTestClient interface {
	Verify(algorithmID types.AlgorithmID, pubkey, message, signature []byte) (bool, error)
	DilithiumVerify(pubkey, message, signature []byte) (bool, error)
	DilithiumKeygen() ([]byte, []byte, error)
	DilithiumSign(privkey, message []byte) ([]byte, error)
	MLKEMKeygen() ([]byte, []byte, error)
	MLKEMEncapsulate(pubkey []byte) ([]byte, []byte, error)
	MLKEMDecapsulate(privkey, ciphertext []byte) ([]byte, error)
}

// SelfTest checks that the loaded libqorepqc is a standards-conformant build
// before the node verifies anything with it. The library is linked
// dynamically, so a stale (pre-FIPS) or substituted file would otherwise only
// show up as signatures silently rejected, or accepted, at run time. It checks:
//
//   - the shared FIPS-204 ML-DSA-87 vector verifies on both verify paths;
//   - the same vector with one flipped bit, or with one trailing byte, fails;
//   - a signature the library makes verifies under an independent FIPS-204
//     implementation (so its keys and signatures are standard ML-DSA-87);
//   - ML-KEM-1024 round-trips, and a ciphertext from the independent
//     implementation decapsulates to the same shared secret.
//
// It makes no state change and costs a few milliseconds.
func SelfTest(c selfTestClient) error {
	pub, _ := hex.DecodeString(katPubKeyHex)
	msg, _ := hex.DecodeString(katMsgHex)
	sig, _ := hex.DecodeString(katSigHex)

	if ok, err := c.Verify(types.AlgorithmDilithium5, pub, msg, sig); err != nil || !ok {
		return fmt.Errorf("the FIPS-204 ML-DSA-87 test vector does not verify (%v): the library is not a FIPS-204 build", err)
	}
	if ok, err := c.DilithiumVerify(pub, msg, sig); err != nil || !ok {
		return fmt.Errorf("the FIPS-204 ML-DSA-87 test vector does not verify on the legacy path (%v)", err)
	}

	flipped := append([]byte{}, sig...)
	flipped[len(flipped)/2] ^= 0x01
	if ok, _ := c.Verify(types.AlgorithmDilithium5, pub, msg, flipped); ok {
		return errors.New("a signature with one flipped bit verifies")
	}
	trailing := append(append([]byte{}, sig...), 0x00)
	if ok, _ := c.Verify(types.AlgorithmDilithium5, pub, msg, trailing); ok {
		return errors.New("a signature with a trailing byte verifies")
	}
	if ok, _ := c.DilithiumVerify(pub, msg, trailing); ok {
		return errors.New("a signature with a trailing byte verifies on the legacy path")
	}

	pk, sk, err := c.DilithiumKeygen()
	if err != nil {
		return fmt.Errorf("ML-DSA-87 keygen: %w", err)
	}
	for i := 0; i < 2; i++ {
		s, err := c.DilithiumSign(sk, msg)
		if err != nil {
			return fmt.Errorf("ML-DSA-87 sign: %w", err)
		}
		if !qpqc.MLDSA87.Verify(pk, msg, s) {
			return errors.New("a signature made by the library does not verify under FIPS-204 ML-DSA-87")
		}
		if ok, err := c.Verify(types.AlgorithmDilithium5, pk, msg, s); err != nil || !ok {
			return fmt.Errorf("the library does not verify its own signature (%v)", err)
		}
	}

	kemPub, kemSk, err := c.MLKEMKeygen()
	if err != nil {
		return fmt.Errorf("ML-KEM-1024 keygen: %w", err)
	}
	ct, ss, err := c.MLKEMEncapsulate(kemPub)
	if err != nil {
		return fmt.Errorf("ML-KEM-1024 encapsulate: %w", err)
	}
	if got, err := c.MLKEMDecapsulate(kemSk, ct); err != nil || !bytes.Equal(got, ss) {
		return fmt.Errorf("ML-KEM-1024 does not round-trip (%v)", err)
	}
	ct2, ss2, err := qpqc.MLKEM1024.Encapsulate(kemPub)
	if err != nil {
		return fmt.Errorf("the library's ML-KEM-1024 public key is not standard: %w", err)
	}
	if got, err := c.MLKEMDecapsulate(kemSk, ct2); err != nil || !bytes.Equal(got, ss2) {
		return fmt.Errorf("the library does not decapsulate a FIPS-203 ML-KEM-1024 ciphertext (%v)", err)
	}
	return nil
}

var (
	selfTestOnce sync.Once
	selfTestErr  error
)

// StartupSelfTest runs SelfTest against the loaded library once per process
// and returns its result on every call.
func StartupSelfTest() error {
	selfTestOnce.Do(func() { selfTestErr = SelfTest(NewFFIClient()) })
	return selfTestErr
}
