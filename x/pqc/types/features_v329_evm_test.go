package types

import (
	"slices"
	"testing"
)

func TestReleaseV329EVMFeatures(t *testing.T) {
	for _, f := range V329EVMFeatures {
		if !slices.Contains(ReleaseV3_2_9ProtocolFeatures, f) {
			t.Fatalf("%s is not in the v3.2.9 release set", f)
		}
		if !slices.Contains(AllProtocolFeatures, f) {
			t.Fatalf("%s is not released", f)
		}
		for _, older := range [][]string{ReleaseV3_2_7ProtocolFeatures, ReleaseV3_2_8ProtocolFeatures} {
			if slices.Contains(older, f) {
				t.Fatalf("%s is in an earlier release set", f)
			}
		}
	}
}
