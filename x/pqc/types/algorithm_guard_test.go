package types

import (
	"fmt"
	"testing"
)

// IsDegeneratePublicKey judges ML-DSA-87 keys only, and
// AlgorithmInfo.Validate accepts any NIST level 1-5 without comparing it to
// Params.MinSecurityLevel. Both are right while the binary ships exactly two
// algorithms (ML-DSA-87 for signatures, ML-KEM-1024 for KEM, both level 5).
//
// This test fails as soon as a third algorithm becomes known to the binary
// (an AlgorithmID constant with a name, a compile-time key size, a signature or
// KEM category, or an entry in the default genesis registry). The release that
// adds it must, before changing reviewedAlgorithms below:
//   - extend IsDegeneratePublicKey with the new algorithm's degenerate keys (or
//     state in a comment why it has none), behind that release's switch;
//   - refuse, in the path that registers the algorithm (genesis, the upgrade
//     handler, any governance message), an AlgorithmInfo whose NISTLevel is
//     below Params.MinSecurityLevel;
//   - add the algorithm's sizes to ExpectedPublicKeySize and the hybrid
//     signature size checks.
var reviewedAlgorithms = map[AlgorithmID]string{
	AlgorithmDilithium5: "ML-DSA-87: degenerate check = all-zero t1 (IsDegeneratePublicKey)",
	AlgorithmMLKEM1024:  "ML-KEM-1024: KEM, keys checked by the KEM registry (kem.go)",
}

func TestThirdAlgorithmNeedsDegenerateAndLevelChecks(t *testing.T) {
	known := map[AlgorithmID]bool{}
	for id := AlgorithmID(1); id < 4096; id++ {
		if id.String() != fmt.Sprintf("algorithm_%d", id) || id.IsSignature() || id.IsKEM() {
			known[id] = true
		}
		if _, ok := ExpectedPublicKeySize(id); ok {
			known[id] = true
		}
		if parsed, err := AlgorithmIDFromString(id.String()); err == nil && parsed == id {
			known[id] = true
		}
	}
	min := DefaultParams().MinSecurityLevel
	for _, a := range DefaultGenesisState().Algorithms {
		known[a.ID] = true
		if int32(a.NISTLevel) < min {
			t.Errorf("default algorithm %s has NIST level %d, below min_security_level %d", a.Name, a.NISTLevel, min)
		}
	}
	for id := range known {
		if _, ok := reviewedAlgorithms[id]; !ok {
			t.Errorf("algorithm %d (%s) is known to the binary but not reviewed for degenerate public keys: "+
				"give IsDegeneratePublicKey its degenerate keys and refuse a NIST level below "+
				"min_security_level where it is registered, then add it to reviewedAlgorithms", id, id)
		}
	}
	for id := range reviewedAlgorithms {
		if !known[id] {
			t.Errorf("reviewed algorithm %d is no longer known; update reviewedAlgorithms", id)
		}
	}
	// The signature algorithm's degenerate rule is in force.
	zero := make([]byte, 2592)
	if !IsDegeneratePublicKey(AlgorithmDilithium5, zero) {
		t.Error("IsDegeneratePublicKey no longer flags an all-zero ML-DSA-87 key")
	}
}
