package types

import "testing"

// The light node reward streaming switch is released with v3.2.9 (enabled by
// its handler at the plan height, and at genesis on a fresh chain).
func TestReleaseV329LightnodeRewardFeatures(t *testing.T) {
	inRelease := map[string]bool{}
	for _, f := range ReleaseV3_2_9ProtocolFeatures {
		inRelease[f] = true
	}
	for _, f := range V329LightnodeRewardFeatures {
		if !inRelease[f] {
			t.Fatalf("%s is not in the v3.2.9 release list", f)
		}
	}
	if len(V329LightnodeRewardFeatures) != 1 || V329LightnodeRewardFeatures[0] != "lightnode-reward-streaming" {
		t.Fatalf("V329LightnodeRewardFeatures = %v", V329LightnodeRewardFeatures)
	}
}
