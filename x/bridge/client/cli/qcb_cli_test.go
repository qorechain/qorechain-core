package cli

import (
	"strings"
	"testing"
)

// Every QCB message and query has a command.
func TestQCBCommandsRegistered(t *testing.T) {
	want := map[string]bool{}
	for _, n := range []string{"qcb-attest-deposit", "qcb-attest-withdrawal", "qcb-withdraw", "qcb-release-signature",
		"qcb-set-route", "qcb-set-asset", "qcb-set-params", "qcb-cancel-change", "qcb-guardian",
		"qcb-resolve-challenge", "qcb-prove-deposit", "qcb-eth-bootstrap", "qcb-cancel-withdrawal", "qcb-prove-not-released", "qcb-finalise-deposit", "qcb-sweep-fees"} {
		want["tx "+n] = true
	}
	for _, n := range []string{"qcb-params", "qcb-routes", "qcb-assets", "qcb-deposit", "qcb-withdrawal",
		"qcb-withdrawals", "qcb-pending-changes", "qcb-eth-light-client"} {
		want["query "+n] = true
	}
	for _, c := range GetTxCmd().Commands() {
		delete(want, "tx "+strings.Fields(c.Use)[0])
	}
	for _, c := range GetQueryCmd().Commands() {
		delete(want, "query "+strings.Fields(c.Use)[0])
	}
	if len(want) != 0 {
		t.Fatalf("missing commands: %v", want)
	}
}
