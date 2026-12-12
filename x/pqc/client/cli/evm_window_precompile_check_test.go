package cli

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/cosmos/cosmos-sdk/client"
)

// R1: a target at a precompile address that is not
// active is reported; active precompiles, Ethereum precompiles and ordinary
// addresses are not.
func TestInactivePrecompileTargets(t *testing.T) {
	active := []string{"0x0000000000000000000000000000000000000901", "0x0000000000000000000000000000000000000C01"}
	targets := []string{
		"0x0000000000000000000000000000000000000800", // staking, inactive
		"0x0000000000000000000000000000000000000801", // distribution, inactive
		"0x0000000000000000000000000000000000000901", // active
		"0x0000000000000000000000000000000000000c01", // active, other case
		"0x0000000000000000000000000000000000000001", // ecrecover
		"0x63c0c19a282a1B52b07dD5a65b58948A07DAE32B", // a contract
	}
	got := inactivePrecompileTargets(targets, active)
	want := []string{"0x0000000000000000000000000000000000000800", "0x0000000000000000000000000000000000000801"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if got := inactivePrecompileTargets(targets[2:], active); len(got) != 0 {
		t.Fatalf("reported %v", got)
	}
}

// Offline the check cannot ask the node: it warns and lets the command go on.
func TestCheckPrecompileTargetsOfflineWarns(t *testing.T) {
	var w bytes.Buffer
	err := checkPrecompileTargets(context.Background(), client.Context{Offline: true},
		[]string{"0x0000000000000000000000000000000000000800"}, &w)
	if err != nil || !strings.Contains(w.String(), "warning") {
		t.Fatalf("err=%v warn=%q", err, w.String())
	}
	w.Reset()
	if err := checkPrecompileTargets(context.Background(), client.Context{Offline: true},
		[]string{"0x63c0c19a282a1B52b07dD5a65b58948A07DAE32B"}, &w); err != nil || w.Len() != 0 {
		t.Fatalf("an ordinary target triggered the check: err=%v warn=%q", err, w.String())
	}
	if f := GetCmdOpenEVMWindow().Flags().Lookup(flagAllowInactivePrecompiles); f == nil {
		t.Fatal("no --allow-inactive-precompiles flag")
	}
}
