package keeper

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	sdkmath "cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// A grantee (or a group policy, or a contract) sends a consent message that
// names an account whose post-quantum key never signed the transaction. The
// ante handler verified the outer signer only, so the context carries the
// grantee as the verified signer. From the outer signer switch every one of
// the four handlers refuses; below it each one executes, as it did.
func TestConsentHandlersRequireTheVerifiedOuterSigner(t *testing.T) {
	victim := windowAddr()
	grantee := sdk.AccAddress(bytes.Repeat([]byte{7}, 20))

	type step struct {
		name string
		run  func(sdk.Context, *msgServer) error
	}
	steps := []step{
		{"open window", func(ctx sdk.Context, s *msgServer) error {
			_, err := s.OpenEVMWindow(ctx, &types.MsgOpenEVMWindow{Sender: victim.String(), Blocks: 10, MaxTxs: 1, MaxValue: sdkmath.NewInt(5)})
			return err
		}},
		{"authorise delegation", func(ctx sdk.Context, s *msgServer) error {
			_, err := s.AuthorizeEVMDelegation(ctx, &types.MsgAuthorizeEVMDelegation{Sender: victim.String(), Delegate: delegateHex, Blocks: 10})
			return err
		}},
		{"clear delegation", func(ctx sdk.Context, s *msgServer) error {
			_, err := s.ClearEVMDelegation(ctx, &types.MsgClearEVMDelegation{Sender: victim.String()})
			return err
		}},
		{"close window", func(ctx sdk.Context, s *msgServer) error {
			_, err := s.CloseEVMWindow(ctx, &types.MsgCloseEVMWindow{Sender: victim.String()})
			return err
		}},
	}

	for _, on := range []bool{false, true} {
		for _, st := range steps {
			for _, signer := range []sdk.AccAddress{grantee, victim, nil} {
				ctx, k := setupKeeper(t)
				enable(t, ctx, k, types.FeatureEVM7702AuthorityConsent)
				if on {
					enable(t, ctx, k, types.FeaturePQCConsentOuterSigner)
				}
				register(t, ctx, k, victim)
				code := newFakeCode()
				code.code[common.BytesToAddress(victim)] = ethtypes.AddressToDelegation(common.HexToAddress(delegateHex))
				k.SetEVMCodeKeeper(code)
				if signer != nil {
					ctx = types.WithVerifiedOuterSigner(ctx, signer)
				}

				err := st.run(ctx, NewMsgServer(k))
				wantRefused := on && !signer.Equals(victim)
				if wantRefused && !errors.Is(err, types.ErrSignerNotPQCVerified) {
					t.Errorf("switch on, %s, signer %v: got %v, want ErrSignerNotPQCVerified", st.name, signer, err)
				}
				if !wantRefused && err != nil {
					t.Errorf("switch=%v, %s, signer %v: %v", on, st.name, signer, err)
				}
			}
		}
	}
}

// Below the switch the check reads nothing: the handler charges exactly the
// gas it did before.
func TestConsentOuterSignerCostsNothingBelowTheSwitch(t *testing.T) {
	victim := windowAddr()
	gas := func(withMark bool) uint64 {
		ctx, k := setupKeeper(t)
		register(t, ctx, k, victim)
		if withMark {
			ctx = types.WithVerifiedOuterSigner(ctx, victim)
		}
		gctx := ctx.WithGasMeter(storetypes.NewGasMeter(1_000_000))
		if _, err := NewMsgServer(k).OpenEVMWindow(gctx, &types.MsgOpenEVMWindow{Sender: victim.String(), Blocks: 10, MaxTxs: 1, MaxValue: sdkmath.NewInt(5)}); err != nil {
			t.Fatal(err)
		}
		return gctx.GasMeter().GasConsumed()
	}
	if a, b := gas(false), gas(true); a != b {
		t.Fatalf("gas differs with the mark below the switch: %d vs %d", a, b)
	}
}

// A rotation or a migration ends the EVM window and the EIP-7702 consent the
// old key authorised, from the switch; below it both survive, as they did.
func TestKeyChangeEndsEVMConsent(t *testing.T) {
	for _, kind := range []string{"rotate", "migrate"} {
		for _, on := range []bool{false, true} {
			feats := []string{types.FeaturePQCRotationReplayGuard}
			if on {
				feats = append(feats, types.FeaturePQCRotationEndsEVMConsent)
			}
			ctx, k := integrityKeeper(t, feats...)
			s := NewMsgServer(k)
			sender := integrityAddr(21)
			addr, _ := sdk.AccAddressFromBech32(sender)
			a, b := newMLDSAKey(t, k), newMLDSAKey(t, k)
			if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: sender, PublicKey: a.pub,
				AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
				t.Fatal(err)
			}
			openWindow(t, ctx, k, addr, 100, 5, 1000)
			if err := k.SetEVMDelegationConsent(ctx, addr, types.EVMDelegationConsent{Delegate: strings.ToLower(delegateHex), ExpiryHeight: 50}); err != nil {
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
				t.Fatalf("%s switch=%v: %v", kind, on, err)
			}
			_, window := k.GetEVMWindow(ctx, addr)
			_, consent := k.GetEVMDelegationConsent(ctx, addr)
			closed := false
			for _, e := range ctx.EventManager().Events() {
				if e.Type == "pqc_evm_window_closed" {
					closed = true
				}
			}
			if on && (window || consent || !closed) {
				t.Errorf("%s switch on: window=%v consent=%v closed event=%v", kind, window, consent, closed)
			}
			if !on && (!window || !consent || closed) {
				t.Errorf("%s switch off: history changed: window=%v consent=%v closed event=%v", kind, window, consent, closed)
			}
		}
	}

	// Nothing to end: no event, no error.
	ctx, k := integrityKeeper(t, types.FeaturePQCRotationEndsEVMConsent)
	sender := integrityAddr(22)
	a, b := newMLDSAKey(t, k), newMLDSAKey(t, k)
	if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: sender, PublicKey: a.pub,
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
		t.Fatal(err)
	}
	ctx = ctx.WithEventManager(sdk.NewEventManager())
	if err := NewMsgServer(k).rotatePQCKeyImpl(ctx, rotateMsg(t, ctx, k, sender, a, b)); err != nil {
		t.Fatal(err)
	}
	for _, e := range ctx.EventManager().Events() {
		if e.Type == "pqc_evm_window_closed" {
			t.Fatal("close event with nothing to close")
		}
	}
}

// A record holding a degenerate key (registered before the registration
// integrity switch) may be replaced by MsgRegisterPQCKeyV2 from the
// degenerate key switch; below it the registration is refused as before.
func TestDegenerateRecordIsReplaceable(t *testing.T) {
	zeroT1 := make([]byte, 2592)
	zeroT1[0] = 0x80
	for _, on := range []bool{false, true} {
		feats := []string{types.FeaturePQCRegistrationIntegrity}
		if on {
			feats = append(feats, types.FeaturePQCDegenerateKeyRefused)
		}
		ctx, k := integrityKeeper(t, feats...)
		s := NewMsgServer(k)
		sender := integrityAddr(23)
		if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: sender, PublicKey: zeroT1,
			AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
			t.Fatal(err)
		}
		key := newMLDSAKey(t, k)
		err := s.registerPQCKeyV2Impl(ctx, &types.MsgRegisterPQCKeyV2{Sender: sender, PublicKey: key.pub,
			AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid})
		if !on {
			if !errors.Is(err, types.ErrAccountAlreadyExists) {
				t.Fatalf("switch off: got %v, want ErrAccountAlreadyExists", err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("switch on: replacement refused: %v", err)
		}
		got, _ := k.GetPQCAccount(ctx, sender)
		if !bytes.Equal(got.PublicKey, key.pub) {
			t.Fatal("record not replaced")
		}
	}

	// A degenerate member key is no usable member key from the switch.
	for _, on := range []bool{false, true} {
		var feats []string
		if on {
			feats = []string{types.FeaturePQCDegenerateKeyRefused}
		}
		ctx, k := integrityKeeper(t, feats...)
		member := integrityAddr(24)
		if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: member, PublicKey: zeroT1,
			AlgorithmID: types.MultisigAlgorithm, KeyType: types.KeyTypeHybrid}); err != nil {
			t.Fatal(err)
		}
		if _, ok := k.MemberKey(ctx, member); ok == on {
			t.Errorf("switch=%v: degenerate member key usable=%v", on, ok)
		}
	}
}
