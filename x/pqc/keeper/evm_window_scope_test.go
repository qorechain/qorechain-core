package keeper

import (
	"strings"
	"testing"

	sdkmath "cosmossdk.io/math"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

func scopedOpen(sender string, native bool, targets ...string) *types.MsgOpenEVMWindow {
	return &types.MsgOpenEVMWindow{
		Sender: sender, Blocks: 100, MaxTxs: 5, MaxValue: sdkmath.NewInt(1000),
		NativeOnly: native, AllowedTargets: targets,
	}
}

// Below the evm-pqc-window-targets feature a window
// cannot be opened with a scope: the holder would believe tokens were bounded
// when the ante handler does not look. From the feature on the scope is stored,
// with the targets in canonical lower case.
func TestOpenEVMWindowScopeWaitsForTheFeature(t *testing.T) {
	ctx, k := setupKeeper(t)
	addr := windowAddr()
	if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: addr.String(), PublicKey: []byte{1}}); err != nil {
		t.Fatal(err)
	}
	srv := NewMsgServer(k)
	target := "0x63C0C19A282A1B52B07DD5A65B58948A07DAE32B"

	if _, err := srv.OpenEVMWindow(ctx, scopedOpen(addr.String(), true)); err == nil ||
		!types.ErrInvalidEVMWindow.Is(err) {
		t.Fatalf("feature off: native_only window must be refused, got %v", err)
	}
	if _, err := srv.OpenEVMWindow(ctx, scopedOpen(addr.String(), false, target)); err == nil {
		t.Fatal("feature off: allowed_targets window must be refused")
	}
	if _, found := k.GetEVMWindow(ctx, addr); found {
		t.Fatal("feature off: a refused open stored a window")
	}

	if err := k.EnableProtocolFeature(ctx, types.FeatureEVMPQCWindowTargets); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.OpenEVMWindow(ctx, scopedOpen(addr.String(), true, target)); err != nil {
		t.Fatalf("feature on: scoped window refused: %v", err)
	}
	w, found := k.GetEVMWindow(ctx, addr)
	if !found || !w.NativeOnly || len(w.AllowedTargets) != 1 || w.AllowedTargets[0] != strings.ToLower(target) {
		t.Fatalf("scope not stored as opened: %+v", w)
	}

	if _, err := srv.OpenEVMWindow(ctx, scopedOpen(addr.String(), false, target, strings.ToLower(target))); err == nil {
		t.Fatal("a duplicated target was accepted")
	}
	if _, err := srv.OpenEVMWindow(ctx, scopedOpen(addr.String(), false, "not-an-address")); err == nil {
		t.Fatal("a malformed target was accepted")
	}
}

// A window opened without a scope is stored byte for byte as before, with or
// without the feature, so its state and every read of it are unchanged.
func TestUnscopedWindowIsStoredAsBefore(t *testing.T) {
	for _, on := range []bool{false, true} {
		ctx, k := setupKeeper(t)
		addr := windowAddr()
		if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: addr.String(), PublicKey: []byte{1}}); err != nil {
			t.Fatal(err)
		}
		if on {
			if err := k.EnableProtocolFeature(ctx, types.FeatureEVMPQCWindowTargets); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := NewMsgServer(k).OpenEVMWindow(ctx, scopedOpen(addr.String(), false)); err != nil {
			t.Fatalf("feature=%v: %v", on, err)
		}
		bz := ctx.KVStore(k.storeKey).Get(types.EVMWindowKey(addr))
		want := `{"expiry_height":101,"max_txs":5,"used_txs":0,"max_value":"1000","used_value":"0","opened_height":1}`
		if string(bz) != want {
			t.Fatalf("feature=%v: stored form changed:\n got %s\nwant %s", on, bz, want)
		}
	}
}
