package keeper

import (
	"bytes"
	"testing"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
	svmtypes "github.com/qorechain/qorechain-core/x/svm/types"
)

func svmWindowFor(t *testing.T, ctx sdk.Context, k Keeper, addr sdk.AccAddress, key []byte) {
	t.Helper()
	var pk [32]byte
	copy(pk[:], key)
	if err := k.SetSVMWindow(ctx, addr, types.SVMAuthWindow{Pubkey: svmtypes.Base58Encode(pk),
		ExpiryHeight: uint64(ctx.BlockHeight()) + 100, MaxTxs: 5, MaxValue: sdkmath.NewInt(10), UsedValue: sdkmath.ZeroInt(),
		OpenedHeight: uint64(ctx.BlockHeight())}); err != nil {
		t.Fatal(err)
	}
}

// A repair by MsgRegisterPQCKeyV2 ends the SVM window the replaced record had,
// from pqc-registration-ends-svm-window; below it the window survives.
func TestRegistrationRepairEndsSVMWindow(t *testing.T) {
	for _, on := range []bool{false, true} {
		feats := []string{types.FeaturePQCRegistrationIntegrity, types.FeatureSVMPQCWindow}
		if on {
			feats = append(feats, types.FeaturePQCRegistrationEndsSVMWindow)
		}
		ctx, k := integrityKeeper(t, feats...)
		s := NewMsgServer(k)
		locked := sdk.AccAddress(bytes.Repeat([]byte{0x52}, 20))
		if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: locked.String(), KeyType: types.KeyTypeClassicalOnly,
			AlgorithmID: types.AlgorithmDilithium5}); err != nil {
			t.Fatal(err)
		}
		svmWindowFor(t, ctx, k, locked, svmKey(3))
		key := newMLDSAKey(t, k)
		if err := s.registerPQCKeyV2Impl(ctx, &types.MsgRegisterPQCKeyV2{Sender: locked.String(), PublicKey: key.pub,
			AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
			t.Fatalf("repair: %v", err)
		}
		_, has := k.GetSVMWindow(ctx, locked)
		_, _, byKey := k.GetSVMWindowByPubkey(ctx, svmKey32(3))
		if on && (has || byKey) {
			t.Errorf("switch on: window=%v key index=%v survived the repair", has, byKey)
		}
		if !on && (!has || !byKey) {
			t.Errorf("switch off: window=%v key index=%v, want kept as before", has, byKey)
		}
	}
}

// The Solana signer resolution asks SVMWindowKeyUsable on every use: from
// svm-window-key-usable-each-use a window whose account's algorithm governance
// disabled, or whose record became replaceable, acts no more; below the switch
// it acts as before.
func TestSVMWindowKeyUsableOnEveryUse(t *testing.T) {
	for _, on := range []bool{false, true} {
		feats := []string{types.FeatureSVMPQCWindow}
		if on {
			feats = append(feats, types.FeatureSVMWindowKeyUsableEachUse)
		}
		ctx, k := integrityKeeper(t, feats...)
		addr := sdk.AccAddress(bytes.Repeat([]byte{0x53}, 20))
		key := newMLDSAKey(t, k)
		if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: addr.String(), PublicKey: key.pub,
			AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
			t.Fatal(err)
		}
		svmWindowFor(t, ctx, k, addr, svmKey(4))
		if !k.SVMWindowKeyUsable(ctx, addr) {
			t.Fatalf("switch=%v: a usable key was refused", on)
		}
		gas := ctx.GasMeter().GasConsumed()
		if err := k.UpdateAlgorithmStatus(ctx, types.AlgorithmDilithium5, types.StatusDisabled); err != nil {
			t.Fatal(err)
		}
		gas = ctx.GasMeter().GasConsumed()
		got := k.SVMWindowKeyUsable(ctx, addr)
		if ctx.GasMeter().GasConsumed() != gas {
			t.Errorf("switch=%v: the check consumed gas", on)
		}
		if on && got {
			t.Error("switch on: a window whose algorithm is disabled still acts")
		}
		if !on && !got {
			t.Error("switch off: the window stopped acting, which changes history")
		}
		// A record that became replaceable (classical only) under an active
		// algorithm.
		if err := k.UpdateAlgorithmStatus(ctx, types.AlgorithmDilithium5, types.StatusActive); err != nil {
			t.Fatal(err)
		}
		if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: addr.String(), KeyType: types.KeyTypeClassicalOnly,
			AlgorithmID: types.AlgorithmDilithium5}); err != nil {
			t.Fatal(err)
		}
		if got := k.SVMWindowKeyUsable(ctx, addr); on == got {
			t.Errorf("switch=%v: replaceable record usable=%v", on, got)
		}
	}
}
