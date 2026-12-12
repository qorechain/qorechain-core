package types

import "testing"

// The second batch of v3.2.9 bug-bounty switches is released with v3.2.9
// (enabled by its handler at the plan height, and at genesis on a fresh
// chain).
func TestReleaseV329Fix2Features(t *testing.T) {
	inRelease := map[string]bool{}
	for _, f := range ReleaseV3_2_9ProtocolFeatures {
		inRelease[f] = true
	}
	for _, f := range V329Fix2Features {
		if !inRelease[f] {
			t.Fatalf("%s is not in the v3.2.9 release list", f)
		}
	}
	if len(V329Fix2Features) != 2 {
		t.Fatalf("V329Fix2Features = %v", V329Fix2Features)
	}
}
