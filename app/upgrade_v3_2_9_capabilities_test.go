package app

import (
	"strings"
	"testing"
)

// The public build checks nothing; the full build refuses to start, naming
// every v3.2.9 handler step its keepers lack.
func TestRequireV329HandlerCapabilities(t *testing.T) {
	type none struct{}
	requireV329HandlerCapabilities(none{}, none{}, none{}, none{}, none{}, false, false)
	defer func() {
		r, _ := recover().(string)
		for _, want := range []string{"CanonicalizeStoredAddresses", "QuarantineKEMSigningRecords", "CanonicalizeLockAddresses",
			"CanonicalizeGrantees", "CloseLegacyOperationsV329", "FailQueuedSVMCallsV329", "EscrowHeld", "UpgradeV329CanonicalPrecompiles"} {
			if !strings.Contains(r, want) {
				t.Errorf("full build without %s: panic %q", want, r)
			}
		}
	}()
	requireV329HandlerCapabilities(none{}, none{}, none{}, none{}, none{}, false, true)
	t.Fatal("the full build started without its v3.2.9 handler steps")
}
