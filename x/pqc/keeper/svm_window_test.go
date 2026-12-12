package keeper

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"testing"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
	svmtypes "github.com/qorechain/qorechain-core/x/svm/types"
)

// svmKey is a real ed25519 public key (a window key must be one someone can
// sign with: svmtypes.IsSolanaSignerKey).
func svmKey(b byte) []byte {
	return []byte(ed25519.NewKeyFromSeed(bytes.Repeat([]byte{b}, ed25519.SeedSize)).Public().(ed25519.PublicKey))
}

func svmKey32(b byte) (p [32]byte) { copy(p[:], svmKey(b)); return p }

func openSVM(addr sdk.AccAddress, key []byte, programs ...string) *types.MsgOpenSVMWindow {
	return &types.MsgOpenSVMWindow{Sender: addr.String(), SVMPubkey: key, Blocks: 100, MaxTxs: 3,
		MaxValue: sdkmath.NewInt(1000), AllowedPrograms: programs}
}

// svmWindowEnv: feature on, account registered, the account is the verified
// outer signer.
func svmWindowEnv(t *testing.T, addr sdk.AccAddress) (sdk.Context, Keeper, *msgServer) {
	ctx, k := setupKeeper(t)
	enable(t, ctx, k, types.FeatureSVMPQCWindow)
	register(t, ctx, k, addr)
	ctx = types.WithVerifiedOuterSigner(ctx, addr)
	return ctx, k, NewMsgServer(k)
}

func TestSVMWindow_OpenResolveClose(t *testing.T) {
	addr := windowAddr()
	ctx, k, s := svmWindowEnv(t, addr)
	ctx = ctx.WithEventManager(sdk.NewEventManager())
	if _, err := s.OpenSVMWindow(ctx, openSVM(addr, svmKey(1))); err != nil {
		t.Fatal(err)
	}
	got, w, ok := k.GetSVMWindowByPubkey(ctx, svmKey32(1))
	if !ok || !got.Equals(addr) || w.MaxTxs != 3 {
		t.Fatalf("resolve: %v %v %+v", ok, got, w)
	}
	if !hasEvent(ctx, types.EventTypeSVMWindowOpened) {
		t.Fatal("no opened event")
	}
	if _, err := s.CloseSVMWindow(ctx, &types.MsgCloseSVMWindow{Sender: addr.String()}); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := k.GetSVMWindowByPubkey(ctx, svmKey32(1)); ok {
		t.Fatal("window resolves after close")
	}
	if !hasEvent(ctx, types.EventTypeSVMWindowClosed) {
		t.Fatal("no closed event")
	}
}

func hasEvent(ctx sdk.Context, typ string) bool {
	for _, e := range ctx.EventManager().Events() {
		if e.Type == typ {
			return true
		}
	}
	return false
}

// Below the v3.2.9 plan height the messages refuse and write nothing.
func TestSVMWindow_WaitsForTheFeature(t *testing.T) {
	addr := windowAddr()
	ctx, k := setupKeeper(t)
	register(t, ctx, k, addr)
	ctx = types.WithVerifiedOuterSigner(ctx, addr)
	s := NewMsgServer(k)
	if _, err := s.OpenSVMWindow(ctx, openSVM(addr, svmKey(1))); !errors.Is(err, types.ErrInvalidSVMWindow) {
		t.Fatalf("open: %v", err)
	}
	if _, err := s.CloseSVMWindow(ctx, &types.MsgCloseSVMWindow{Sender: addr.String()}); !errors.Is(err, types.ErrInvalidSVMWindow) {
		t.Fatalf("close: %v", err)
	}
	if _, ok := k.GetSVMWindow(ctx, addr); ok {
		t.Fatal("window stored below the feature")
	}
}

// Authz, a group or a contract: the message names an account that is not
// the transaction's verified post-quantum signer. Refused for open and
// close, whatever the v3.2.8 outer-signer switch says.
func TestSVMWindow_RequiresTheVerifiedOuterSigner(t *testing.T) {
	victim := windowAddr()
	grantee := sdk.AccAddress(bytes.Repeat([]byte{7}, 20))
	for _, signer := range []sdk.AccAddress{grantee, nil} {
		ctx, k := setupKeeper(t)
		enable(t, ctx, k, types.FeatureSVMPQCWindow)
		register(t, ctx, k, victim)
		if signer != nil {
			ctx = types.WithVerifiedOuterSigner(ctx, signer)
		}
		s := NewMsgServer(k)
		if _, err := s.OpenSVMWindow(ctx, openSVM(victim, svmKey(1))); !errors.Is(err, types.ErrSignerNotPQCVerified) {
			t.Errorf("open, signer %v: %v", signer, err)
		}
		if _, err := s.CloseSVMWindow(ctx, &types.MsgCloseSVMWindow{Sender: victim.String()}); !errors.Is(err, types.ErrSignerNotPQCVerified) {
			t.Errorf("close, signer %v: %v", signer, err)
		}
	}
	// The consent limiter list covers both messages, so authz cannot carry them.
	urls := types.PQCConsentMsgTypeURLs()
	for _, want := range []string{sdk.MsgTypeURL(&types.MsgOpenSVMWindow{}), sdk.MsgTypeURL(&types.MsgCloseSVMWindow{})} {
		found := false
		for _, u := range urls {
			found = found || u == want
		}
		if !found {
			t.Errorf("%s missing from the consent limiter list", want)
		}
	}
}

func TestSVMWindow_NeedsARegisteredKey(t *testing.T) {
	addr := windowAddr()
	ctx, k := setupKeeper(t)
	enable(t, ctx, k, types.FeatureSVMPQCWindow)
	ctx = types.WithVerifiedOuterSigner(ctx, addr)
	if _, err := NewMsgServer(k).OpenSVMWindow(ctx, openSVM(addr, svmKey(1))); !errors.Is(err, types.ErrInvalidSVMWindow) {
		t.Fatalf("got %v", err)
	}
}

// One key authorises one account: another account cannot claim a key a live
// window names (it would redirect the key's transactions to itself).
func TestSVMWindow_KeyBelongsToOneAccount(t *testing.T) {
	a := windowAddr()
	b := sdk.AccAddress([]byte("another-svm-account1"))
	ctx, k, s := svmWindowEnv(t, a)
	if _, err := s.OpenSVMWindow(ctx, openSVM(a, svmKey(1))); err != nil {
		t.Fatal(err)
	}
	register(t, ctx, k, b)
	ctxB := types.WithVerifiedOuterSigner(ctx, b)
	if _, err := s.OpenSVMWindow(ctxB, openSVM(b, svmKey(1))); !errors.Is(err, types.ErrInvalidSVMWindow) {
		t.Fatalf("second account took the key: %v", err)
	}
	if got, _, _ := k.GetSVMWindowByPubkey(ctx, svmKey32(1)); !got.Equals(a) {
		t.Fatal("index redirected")
	}
	// Reopening with a new key drops the old key's index.
	if _, err := s.OpenSVMWindow(ctx, openSVM(a, svmKey(2))); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := k.GetSVMWindowByPubkey(ctx, svmKey32(1)); ok {
		t.Fatal("old key still authorised after the window was replaced")
	}
	if _, err := s.OpenSVMWindow(ctxB, openSVM(b, svmKey(1))); err != nil {
		t.Fatalf("freed key: %v", err)
	}
}

func TestSVMWindow_Charges(t *testing.T) {
	addr := windowAddr()
	ctx, k, s := svmWindowEnv(t, addr)
	if _, err := s.OpenSVMWindow(ctx, openSVM(addr, svmKey(1))); err != nil {
		t.Fatal(err)
	}
	ctx = ctx.WithEventManager(sdk.NewEventManager())
	if err := k.ChargeSVMWindowTx(ctx, addr, sdkmath.NewInt(5), "sig1"); err != nil {
		t.Fatal(err)
	}
	if err := k.ChargeSVMWindowValue(ctx, addr, sdkmath.NewInt(995), "sig1"); err != nil {
		t.Fatal(err)
	}
	if err := k.ChargeSVMWindowValue(ctx, addr, sdkmath.NewInt(1), "sig1"); !errors.Is(err, types.ErrSVMWindowExhausted) {
		t.Fatalf("over value: %v", err)
	}
	n := 0
	for _, e := range ctx.EventManager().Events() {
		if e.Type == types.EventTypeSVMWindowUsed {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("%d pqc_svm_window_used events, want 2", n)
	}
	// The value is used up: a further transaction (even fee 0) is still
	// admitted only while the count and height allow, and a fee is refused.
	if err := k.ChargeSVMWindowTx(ctx, addr, sdkmath.NewInt(5), "sig2"); !errors.Is(err, types.ErrSVMWindowExhausted) {
		t.Fatalf("fee over value: %v", err)
	}
	if err := k.ChargeSVMWindowTx(ctx, addr, sdkmath.ZeroInt(), "sig2"); err != nil {
		t.Fatal(err)
	}
	if err := k.ChargeSVMWindowTx(ctx, addr, sdkmath.ZeroInt(), "sig3"); err != nil {
		t.Fatal(err)
	}
	if err := k.ChargeSVMWindowTx(ctx, addr, sdkmath.ZeroInt(), "sig4"); !errors.Is(err, types.ErrSVMWindowExhausted) {
		t.Fatalf("over count: %v", err)
	}
	// Expiry.
	late := ctx.WithBlockHeight(ctx.BlockHeight() + 101)
	if err := k.ChargeSVMWindowValue(late, addr, sdkmath.NewInt(0), "x"); err != nil {
		t.Fatal("a zero charge is a no-op")
	}
	if _, w, _ := k.GetSVMWindowByPubkey(late, svmKey32(1)); uint64(late.BlockHeight()) <= w.ExpiryHeight {
		t.Fatal("window not expired")
	}
}

// A key rotation or migration ends the SVM window, from the feature.
func TestSVMWindow_KeyChangeEndsIt(t *testing.T) {
	for _, kind := range []string{"rotate", "migrate"} {
		ctx, k := integrityKeeper(t, types.FeaturePQCRotationReplayGuard, types.FeatureSVMPQCWindow)
		s := NewMsgServer(k)
		sender := integrityAddr(31)
		addr, _ := sdk.AccAddressFromBech32(sender)
		a, b := newMLDSAKey(t, k), newMLDSAKey(t, k)
		if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: sender, PublicKey: a.pub,
			AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
			t.Fatal(err)
		}
		if err := k.SetSVMWindow(ctx, addr, types.SVMAuthWindow{Pubkey: svmtypes.Base58Encode(svmKey32(3)),
			ExpiryHeight: 100, MaxTxs: 1, MaxValue: sdkmath.NewInt(1), UsedValue: sdkmath.ZeroInt()}); err != nil {
			t.Fatal(err)
		}
		ctx = ctx.WithEventManager(sdk.NewEventManager())
		var err error
		switch kind {
		case "rotate":
			err = s.rotatePQCKeyImpl(ctx, rotateMsg(t, ctx, k, sender, a, b))
		case "migrate":
			if err := k.SetMigration(ctx, types.MigrationInfo{FromAlgorithmID: types.AlgorithmDilithium5, ToAlgorithmID: types.AlgorithmDilithium5}); err != nil {
				t.Fatal(err)
			}
			bz := types.MigrationSignBytesLegacy(ctx.ChainID(), sender, uint32(types.AlgorithmDilithium5), uint32(types.AlgorithmDilithium5), ctx.BlockHeight())
			err = s.migratePQCKeyImpl(ctx, &types.MsgMigratePQCKey{Sender: sender, OldPublicKey: a.pub, NewPublicKey: b.pub,
				NewAlgorithmID: types.AlgorithmDilithium5, OldSignature: a.sign(t, k, bz), NewSignature: b.sign(t, k, bz)})
		}
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if _, ok := k.GetSVMWindow(ctx, addr); ok {
			t.Fatalf("%s: window survived", kind)
		}
		if _, _, ok := k.GetSVMWindowByPubkey(ctx, svmKey32(3)); ok {
			t.Fatalf("%s: key index survived", kind)
		}
		if !hasEvent(ctx, types.EventTypeSVMWindowClosed) {
			t.Fatalf("%s: no closed event", kind)
		}
	}
}

func TestSVMWindow_GenesisRoundTrip(t *testing.T) {
	addr := windowAddr()
	ctx, k, s := svmWindowEnv(t, addr)
	if _, err := s.OpenSVMWindow(ctx, openSVM(addr, svmKey(4), svmtypes.Base58Encode(svmtypes.SPLTokenAddress))); err != nil {
		t.Fatal(err)
	}
	gs := k.ExportGenesis(ctx)
	if len(gs.SVMWindows) != 1 {
		t.Fatalf("exported %d windows", len(gs.SVMWindows))
	}
	gs.Accounts = nil // the test's placeholder key record is not a valid key
	if err := gs.Validate(); err != nil {
		t.Fatal(err)
	}
	ctx2, k2 := setupKeeper(t)
	k2.InitGenesis(ctx2, *gs)
	got, w, ok := k2.GetSVMWindowByPubkey(ctx2, svmKey32(4))
	if !ok || !got.Equals(addr) || len(w.AllowedPrograms) != 1 {
		t.Fatalf("imported: %v %v %+v", ok, got, w)
	}
}
