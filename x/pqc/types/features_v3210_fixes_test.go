package types

import "testing"

// The v3.2.10 switches are released with v3.2.10 only: in its release list,
// known to the binary, and in no earlier release.
func TestReleaseV3210Features(t *testing.T) {
	if len(ReleaseV3_2_10ProtocolFeatures) != len(V3210FixFeatures)+len(V3210XVMSVMFeatures) ||
		len(V3210FixFeatures) != 9 || len(V3210XVMSVMFeatures) != 3 {
		t.Fatalf("v3.2.10 release list %v", ReleaseV3_2_10ProtocolFeatures)
	}
	earlier := map[string]bool{}
	for _, l := range [][]string{ReleaseV3_2_0ProtocolFeatures, ReleaseV3_2_2ProtocolFeatures, ReleaseV3_2_3ProtocolFeatures,
		ReleaseV3_2_4ProtocolFeatures, ReleaseV3_2_5ProtocolFeatures, ReleaseV3_2_6ProtocolFeatures, ReleaseV3_2_7ProtocolFeatures,
		ReleaseV3_2_8ProtocolFeatures, ReleaseV3_2_9ProtocolFeatures} {
		for _, f := range l {
			earlier[f] = true
		}
	}
	for _, f := range ReleaseV3_2_10ProtocolFeatures {
		if earlier[f] {
			t.Fatalf("%s is in an earlier release", f)
		}
		if !KnownProtocolFeature(f) {
			t.Fatalf("%s is unknown to the binary", f)
		}
	}
}
