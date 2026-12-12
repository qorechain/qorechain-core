package types

import (
	"slices"
	"testing"
)

// The incident-variant switches are released with v3.2.9 and with no earlier
// release.
func TestReleaseV329IncidentFeatures(t *testing.T) {
	for _, f := range V329IncidentFeatures {
		if !slices.Contains(ReleaseV3_2_9ProtocolFeatures, f) {
			t.Fatalf("%s is not in the v3.2.9 release list", f)
		}
		for _, older := range [][]string{ReleaseV3_2_7ProtocolFeatures, ReleaseV3_2_8ProtocolFeatures} {
			if slices.Contains(older, f) {
				t.Fatalf("%s is in an earlier release list", f)
			}
		}
	}
	if !slices.Contains(V329IncidentFeatures, FeatureSVMLaneCircuitBreaker) {
		t.Fatal("svm-lane-circuit-breaker missing")
	}
}
