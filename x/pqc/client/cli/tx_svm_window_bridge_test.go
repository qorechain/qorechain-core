package cli

import (
	"bytes"
	"crypto/ed25519"
	"strings"
	"testing"

	sdkmath "cosmossdk.io/math"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// The EVM bridge budget of the SVM window (v3.2.10): CLI flags, the message
// fields as SDKs see them (proto field numbers 10 and 11, JSON names) and
// the request's bounds.
func TestOpenSVMWindowBridgeBudget(t *testing.T) {
	cmd := GetCmdOpenSVMWindow()
	for _, f := range []string{flagBridgeMaxTxs, flagBridgeMaxValue} {
		if cmd.Flags().Lookup(f) == nil {
			t.Fatalf("open-svm-window has no --%s", f)
		}
	}
	if v, _ := cmd.Flags().GetUint64(flagBridgeMaxTxs); v != 0 {
		t.Fatalf("--%s defaults to %d, want 0 (no bridge authority)", flagBridgeMaxTxs, v)
	}

	priv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, 32))
	five := sdkmath.NewInt(5_000)
	msg := types.MsgOpenSVMWindow{
		Sender: "qor1sender", SVMPubkey: priv.Public().(ed25519.PublicKey), Blocks: 10, MaxTxs: 1,
		MaxValue: sdkmath.NewInt(1), BridgeMaxTxs: 3, BridgeMaxValue: &five,
	}
	if err := msg.Validate(); err != nil || !msg.HasBridgeBudget() {
		t.Fatalf("a bridge budget: %v", err)
	}
	bz, err := msg.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	// Field 10 (varint) and field 11 (bytes) are on the wire.
	if !bytes.Contains(bz, []byte{10 << 3, 3}) || !bytes.Contains(bz, append([]byte{11<<3 | 2, 4}, "5000"...)) {
		t.Fatalf("wire %x", bz)
	}
	var back types.MsgOpenSVMWindow
	if err := back.Unmarshal(bz); err != nil || back.BridgeMaxTxs != 3 || !back.BridgeMaxValue.Equal(five) {
		t.Fatalf("round trip: %+v %v", back, err)
	}

	none := msg
	none.BridgeMaxTxs, none.BridgeMaxValue = 0, nil
	if none.HasBridgeBudget() {
		t.Fatal("no budget reported as one")
	}
	zero := sdkmath.ZeroInt()
	if withZero := none; func() bool { withZero.BridgeMaxValue = &zero; return !withZero.HasBridgeBudget() }() {
		t.Fatal("a request carrying bridge_max_value (zero) is not reported as setting the budget")
	}
	bad := msg
	bad.BridgeMaxTxs = 0
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "bridge_max_value needs bridge_max_txs") {
		t.Fatalf("value without txs: %v", err)
	}
	bad = msg
	bad.BridgeMaxTxs = types.MaxEVMWindowTxs + 1
	if err := bad.Validate(); err == nil {
		t.Fatal("bridge_max_txs above the maximum accepted")
	}
	neg := sdkmath.NewInt(-1)
	bad = msg
	bad.BridgeMaxValue = &neg
	if err := bad.Validate(); err == nil {
		t.Fatal("a negative bridge_max_value accepted")
	}
}
