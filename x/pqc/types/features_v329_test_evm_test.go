package types

import (
	"slices"
	"testing"
)

func TestReleaseV329TestEVMFeatures(t *testing.T) {
	for _, f := range V329TestEVMFeatures {
		if !slices.Contains(ReleaseV3_2_9ProtocolFeatures, f) || !slices.Contains(AllProtocolFeatures, f) {
			t.Fatalf("%s is not released with v3.2.9", f)
		}
		for _, older := range [][]string{ReleaseV3_2_7ProtocolFeatures, ReleaseV3_2_8ProtocolFeatures} {
			if slices.Contains(older, f) {
				t.Fatalf("%s is in an earlier release set", f)
			}
		}
	}
}
