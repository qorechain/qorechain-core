package pqc

import (
	"bytes"
	"testing"

	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// runCapture runs the two PQC decorators as the ante chain does and returns
// the context the transaction's messages would execute in.
func runCapture(ctx sdk.Context, decorators func(next sdk.AnteHandler) sdk.AnteHandler, tx sdk.Tx, simulate bool) (sdk.Context, bool, error) {
	var got sdk.Context
	reached := false
	next := func(c sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) { got, reached = c, true; return c, nil }
	_, err := decorators(next)(ctx, tx, simulate)
	return got, reached, err
}

// The hybrid decorator records every signer whose post-quantum signature it
// verified, and only those, on the context the messages execute in: in
// delivery, in the mempool, and (without the cryptographic check, as for the
// transaction itself) in simulation.
func TestHybridDecoratorRecordsVerifiedOuterSigners(t *testing.T) {
	for _, mode := range []struct {
		name              string
		checkTx, simulate bool
	}{{"deliver", false, false}, {"checktx", true, false}, {"simulate", true, true}} {
		// One keyed signer with a valid hybrid signature and one keyless
		// signer admitted on its classical key (optional mode).
		s := newBoundSetup(t, 1, 1)
		keyed, keyless := sdk.AccAddress(s.tx.signers[0]), sdk.AccAddress(s.tx.signers[1])
		p := s.k.GetParams(s.ctx)
		p.AllowClassicalFallback = true
		if err := s.k.SetParams(s.ctx, p); err != nil {
			t.Fatal(err)
		}
		ctx := s.ctx.WithIsCheckTx(mode.checkTx).WithGasMeter(storetypes.NewGasMeter(1 << 62)).WithEventManager(sdk.NewEventManager())
		got, reached, err := runCapture(ctx, func(next sdk.AnteHandler) sdk.AnteHandler {
			hybrid := func(c sdk.Context, tx sdk.Tx, sim bool) (sdk.Context, error) {
				return NewPQCHybridVerifyDecorator(s.k, s.client).AnteHandle(c, tx, sim, next)
			}
			return func(c sdk.Context, tx sdk.Tx, sim bool) (sdk.Context, error) {
				return NewPQCVerifyDecorator(s.k, s.client).AnteHandle(c, tx, sim, hybrid)
			}
		}, s.tx, mode.simulate)
		if err != nil || !reached {
			t.Fatalf("%s: reached=%v err=%v", mode.name, reached, err)
		}
		if !types.IsVerifiedOuterSigner(got, keyed) {
			t.Errorf("%s: the keyed signer is not recorded as verified", mode.name)
		}
		if types.IsVerifiedOuterSigner(got, keyless) {
			t.Errorf("%s: a signer admitted on its classical key alone is recorded as verified", mode.name)
		}
		// A granter the inner message of a MsgExec would name never signed.
		if types.IsVerifiedOuterSigner(got, sdk.AccAddress(bytes.Repeat([]byte{0x99}, 20))) {
			t.Errorf("%s: an account that did not sign is recorded", mode.name)
		}
	}

	// A signer whose verification fails is never recorded: the transaction
	// stops in the ante.
	s := newBoundSetup(t, 1, 0)
	addr := sdk.AccAddress(s.tx.signers[0]).String()
	acct, _ := s.k.GetPQCAccount(s.ctx, addr)
	other, _, err := s.client.Keygen(types.AlgorithmDilithium5)
	if err != nil {
		t.Fatal(err)
	}
	acct.PublicKey = other // the signature was made with another key
	if err := s.k.SetPQCAccount(s.ctx, acct); err != nil {
		t.Fatal(err)
	}
	ctx := s.ctx.WithGasMeter(storetypes.NewGasMeter(1 << 62)).WithEventManager(sdk.NewEventManager())
	if _, reached, err := runCapture(ctx, func(next sdk.AnteHandler) sdk.AnteHandler {
		return func(c sdk.Context, tx sdk.Tx, sim bool) (sdk.Context, error) {
			return NewPQCHybridVerifyDecorator(s.k, s.client).AnteHandle(c, tx, sim, next)
		}
	}, s.tx, false); err == nil || reached {
		t.Fatalf("unverifiable signature reached the messages: err=%v", err)
	}
}

// A multisig signer whose member set met its threshold is a verified signer.
func TestMultisigSignerRecordedAsVerified(t *testing.T) {
	f := newMSFixture(t, types.FeaturePQCMultisig)
	ctx, tx := f.signed(t, 0, 2)
	for _, sim := range []bool{false, true} {
		c := ctx.WithIsCheckTx(sim).WithGasMeter(storetypes.NewGasMeter(1 << 62)).WithEventManager(sdk.NewEventManager())
		got, reached, err := runCapture(c, func(next sdk.AnteHandler) sdk.AnteHandler {
			hybrid := func(c sdk.Context, tx sdk.Tx, s bool) (sdk.Context, error) {
				return NewPQCHybridVerifyDecorator(f.k, f.client).AnteHandle(c, tx, s, next)
			}
			return func(c sdk.Context, tx sdk.Tx, s bool) (sdk.Context, error) {
				return NewPQCVerifyDecorator(f.k, f.client).AnteHandle(c, tx, s, hybrid)
			}
		}, tx, sim)
		if err != nil || !reached {
			t.Fatalf("simulate=%v: reached=%v err=%v", sim, reached, err)
		}
		if !types.IsVerifiedOuterSigner(got, f.addr) {
			t.Errorf("simulate=%v: the multisig signer is not recorded as verified", sim)
		}
	}
}

// A stored degenerate key (all-zero t1) verifies anything. From the switch
// the hybrid check refuses a signature from it, in delivery and simulation;
// below it the forged signature is accepted, as it was.
func TestDegenerateStoredKeyRefused(t *testing.T) {
	for _, on := range []bool{false, true} {
		var feats []string
		if on {
			feats = []string{types.FeaturePQCDegenerateKeyRefused}
		}
		for _, sim := range []bool{false, true} {
			s := newBoundSetup(t, 1, 0, feats...)
			addr := sdk.AccAddress(s.tx.signers[0]).String()
			acct, _ := s.k.GetPQCAccount(s.ctx, addr)
			zeroT1 := make([]byte, len(acct.PublicKey))
			copy(zeroT1, acct.PublicKey[:32])
			acct.PublicKey = zeroT1
			if err := s.k.SetPQCAccount(s.ctx, acct); err != nil {
				t.Fatal(err)
			}
			setHybridMode(t, s.ctx, s.k, types.HybridRequired)
			// The signature in the transaction was made with the real key,
			// which against a zero-t1 key still verifies only if forged; what
			// matters here is which check refuses first.
			_, err := s.runBoth(t, sim, sim)
			if on && !types.ErrWeakPQCKey.Is(err) {
				t.Errorf("switch on simulate=%v: got %v, want ErrWeakPQCKey", sim, err)
			}
			if !on && types.ErrWeakPQCKey.Is(err) {
				t.Errorf("switch off simulate=%v: refused for the degenerate key: %v", sim, err)
			}
		}
	}
}

// The owner of a degenerate record repairs it with a classical-only
// MsgRegisterPQCKeyV2 from the switch; below it a keyed account may not.
func TestDegenerateRecordRepairableClassically(t *testing.T) {
	zeroT1 := make([]byte, 2592)
	zeroT1[0] = 0x80
	sender := bytes.Repeat([]byte{0x42}, 20)
	addr := sdk.AccAddress(sender).String()
	for _, on := range []bool{false, true} {
		feats := []string{types.FeaturePQCRegistrationIntegrity, types.FeaturePQCKeyedAccountMaintenanceHybrid}
		if on {
			feats = append(feats, types.FeaturePQCDegenerateKeyRefused)
		}
		ctx, k := anteKeeper(t, feats...)
		if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: addr, PublicKey: zeroT1,
			AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
			t.Fatal(err)
		}
		tx := anteTx{signers: [][]byte{sender}, msgs: []sdk.Msg{&types.MsgRegisterPQCKeyV2{Sender: addr,
			PublicKey: bytes.Repeat([]byte{7}, 2592), AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}}}
		ran, err := runHybrid(ctx.WithGasMeter(storetypes.NewInfiniteGasMeter()), k, tx)
		if on && (err != nil || !ran) {
			t.Errorf("switch on: repair refused: %v", err)
		}
		if !on && err == nil {
			t.Error("switch off: a keyed account's classical registration passed")
		}
	}
}

// From the switch a key message carrying a degenerate key is refused before
// the fee, in the ante's stateless rules; below it it reaches the handler.
func TestDegenerateKeyMessageRefusedStatelessly(t *testing.T) {
	sender := bytes.Repeat([]byte{0x43}, 20)
	addr := sdk.AccAddress(sender).String()
	for _, on := range []bool{false, true} {
		var feats []string
		if on {
			feats = []string{types.FeaturePQCDegenerateKeyRefused}
		}
		ctx, k := anteKeeper(t, feats...)
		tx := anteTx{signers: [][]byte{sender}, msgs: []sdk.Msg{&types.MsgRegisterPQCKeyV2{Sender: addr,
			PublicKey: make([]byte, 2592), AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}}}
		_, err := runHybrid(ctx.WithGasMeter(storetypes.NewInfiniteGasMeter()), k, tx)
		if on != types.ErrWeakPQCKey.Is(err) {
			t.Errorf("switch=%v: got %v", on, err)
		}
	}
}
