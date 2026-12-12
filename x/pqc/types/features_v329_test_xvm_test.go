package types

import "testing"

// The cross-VM test-round switches are released with v3.2.9.
func TestReleaseV329TestXVMFeatures(t *testing.T) {
	inRelease := map[string]bool{}
	for _, f := range ReleaseV3_2_9ProtocolFeatures {
		inRelease[f] = true
	}
	for _, f := range V329TestXVMFeatures {
		if !inRelease[f] {
			t.Fatalf("%s is not in the v3.2.9 release list", f)
		}
	}
	if len(V329TestXVMFeatures) != 9 {
		t.Fatalf("V329TestXVMFeatures = %v", V329TestXVMFeatures)
	}
	// qcb-blocked-recipient-refused was read by no code (the
	// QCB candidate/vote model, R10 and N11, covers its finding) and is not
	// released.
	if inRelease["qcb-blocked-recipient-refused"] {
		t.Fatal("qcb-blocked-recipient-refused is in the v3.2.9 release list")
	}
}
