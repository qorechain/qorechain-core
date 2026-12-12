package keeper

import (
	"strings"
	"testing"

	sdkmath "cosmossdk.io/math"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// The EVM bridge budget of the SVM window (crossvm-bridge-svm, v3.2.10): set
// only by the account's own window message and only from the switch, kept
// apart from the on-behalf budget, charged on its own, shown by the query.
func TestSVMWindow_BridgeBudget(t *testing.T) {
	addr := windowAddr()
	ctx, k := setupKeeper(t)
	enable(t, ctx, k, types.FeatureSVMPQCWindow)
	register(t, ctx, k, addr)
	s := NewMsgServer(k)
	signed := types.WithVerifiedOuterSigner(ctx, addr)
	hundred, fifty := sdkmath.NewInt(100), sdkmath.NewInt(50)

	// Below the switch: a request carrying either field is refused.
	open := openSVM(addr, svmKey(1))
	open.BridgeMaxTxs, open.BridgeMaxValue = 2, &hundred
	if _, err := s.OpenSVMWindow(signed, open); err == nil || !strings.Contains(err.Error(), "not enabled at this height") {
		t.Fatalf("bridge budget below the switch: %v", err)
	}
	zero := sdkmath.ZeroInt()
	onlyValue := openSVM(addr, svmKey(1))
	onlyValue.BridgeMaxValue = &zero
	if _, err := s.OpenSVMWindow(signed, onlyValue); err == nil {
		t.Fatal("bridge_max_value (zero) accepted below the switch")
	}

	// A window with only an on-behalf budget (as every window opened before
	// the switch): no bridge call.
	ob := openSVM(addr, svmKey(1))
	ob.OnBehalfMaxTxs, ob.OnBehalfMaxValue = 3, &hundred
	if _, err := s.OpenSVMWindow(signed, ob); err != nil {
		t.Fatal(err)
	}
	enable(t, ctx, k, types.FeatureCrossVMBridgeSVM)
	if err := k.ChargeSVMWindowBridgeTx(ctx, addr); err == nil {
		t.Fatal("an on-behalf budget admitted a bridge call")
	}

	// From the switch: the bridge budget, separate from the on-behalf one.
	open = openSVM(addr, svmKey(2))
	open.OnBehalfMaxTxs, open.OnBehalfMaxValue = 3, &hundred
	open.BridgeMaxTxs, open.BridgeMaxValue = 1, &fifty
	if _, err := s.OpenSVMWindow(signed, open); err != nil {
		t.Fatal(err)
	}
	if err := k.ChargeSVMWindowBridgeTx(ctx, addr); err != nil {
		t.Fatal(err)
	}
	if err := k.ChargeSVMWindowBridgeValue(ctx, addr, sdkmath.NewInt(51)); err == nil {
		t.Fatal("bridge value above its bound")
	}
	if err := k.ChargeSVMWindowBridgeValue(ctx, addr, fifty); err != nil {
		t.Fatal(err)
	}
	if err := k.ChargeSVMWindowBridgeTx(ctx, addr); err == nil {
		t.Fatal("bridge budget exhausted but admitted")
	}
	w, _ := k.GetSVMWindow(ctx, addr)
	if w.OnBehalfUsedTxs != 0 || !w.OnBehalfUsed().IsZero() || w.BridgeUsedTxs != 1 || !w.BridgeUsed().Equal(fifty) {
		t.Fatalf("budgets mixed: %+v", w)
	}
	// The on-behalf budget is untouched and still usable.
	if err := k.ChargeSVMWindowOnBehalfTx(ctx, addr); err != nil {
		t.Fatal(err)
	}
	res, err := NewQueryServer(k).SVMWindow(ctx, &types.QuerySVMWindowRequest{Address: addr.String()})
	if err != nil {
		t.Fatal(err)
	}
	if res.BridgeMaxTxs != 1 || res.BridgeUsedTxs != 1 || res.BridgeMaxValue != "50" || res.BridgeUsedValue != "50" {
		t.Fatalf("query: %+v", res)
	}
}
