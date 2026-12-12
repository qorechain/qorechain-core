package types

import "testing"

// The lock end switch is released with v3.2.9 (enabled by its handler at
// the plan height, and at genesis on a fresh chain).
func TestReleaseV329LockEndFeatures(t *testing.T) {
	inRelease := map[string]bool{}
	for _, f := range ReleaseV3_2_9ProtocolFeatures {
		inRelease[f] = true
	}
	for _, f := range V329LockEndFeatures {
		if !inRelease[f] {
			t.Fatalf("%s is not in the v3.2.9 release list", f)
		}
	}
	if len(V329LockEndFeatures) != 1 || V329LockEndFeatures[0] != "stakingtier-lockend-clamped" {
		t.Fatalf("V329LockEndFeatures = %v", V329LockEndFeatures)
	}
}
