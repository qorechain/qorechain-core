package types

import (
	"slices"
	"testing"
)

// The audit regression switches are released with v3.2.9.
func TestReleaseV329AuditFeatures(t *testing.T) {
	for _, f := range V329AuditFeatures {
		if !slices.Contains(ReleaseV3_2_9ProtocolFeatures, f) {
			t.Fatalf("%s is not in the v3.2.9 release list", f)
		}
	}
	if len(V329AuditFeatures) != 9 {
		t.Fatalf("V329AuditFeatures = %v", V329AuditFeatures)
	}
}
