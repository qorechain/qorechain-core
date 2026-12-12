package keeper

import (
	"bytes"
	"errors"
	"testing"

	"cosmossdk.io/log"
	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/govauth"
	"github.com/qorechain/qorechain-core/x/pqc/ffi"
	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// v3.2.3 key integrity: registration,
// 0506, 0521, 0372, 0487 (rotation replay), 0453 (algorithm governance).

func integrityKeeper(t *testing.T, features ...string) (sdk.Context, Keeper) {
	t.Helper()
	ctx, k := setupKeeper(t)
	k = NewKeeper(codec.NewProtoCodec(codectypes.NewInterfaceRegistry()), k.storeKey, ffi.NewFFIClient(), log.NewNopLogger())
	for _, a := range []types.AlgorithmInfo{types.DefaultDilithium5Info(), types.DefaultMLKEM1024Info()} {
		if err := k.RegisterAlgorithm(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range features {
		if err := k.EnableProtocolFeature(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	return ctx.WithChainID("qorechain-test"), k
}

func integrityAddr(b byte) string { return sdk.AccAddress(bytes.Repeat([]byte{b}, 20)).String() }

type mldsaKey struct{ pub, sk []byte }

func newMLDSAKey(t *testing.T, k Keeper) mldsaKey {
	t.Helper()
	pub, sk, err := k.PQCClient().Keygen(types.AlgorithmDilithium5)
	if err != nil {
		t.Fatal(err)
	}
	return mldsaKey{pub, sk}
}

func (m mldsaKey) sign(t *testing.T, k Keeper, msg []byte) []byte {
	t.Helper()
	sig, err := k.PQCClient().Sign(types.AlgorithmDilithium5, m.sk, msg)
	if err != nil {
		t.Fatal(err)
	}
	return sig
}

func TestRegistrationIntegrity(t *testing.T) {
	zeroT1 := make([]byte, 2592)
	zeroT1[0] = 0x80
	cases := []struct {
		name    string
		keyType string
		pub     []byte
	}{
		{"classical_only empty", types.KeyTypeClassicalOnly, nil},
		{"hybrid t1 zero", types.KeyTypeHybrid, zeroT1},
		{"hybrid all zero", types.KeyTypeHybrid, make([]byte, 2592)},
	}
	for _, c := range cases {
		for _, on := range []bool{false, true} {
			var feats []string
			if on {
				feats = []string{types.FeaturePQCRegistrationIntegrity}
			}
			ctx, k := integrityKeeper(t, feats...)
			s := NewMsgServer(k)
			errV1 := s.registerPQCKeyImpl(ctx, &types.MsgRegisterPQCKey{Sender: integrityAddr(1), DilithiumPubkey: c.pub, KeyType: c.keyType})
			errV2 := s.registerPQCKeyV2Impl(ctx, &types.MsgRegisterPQCKeyV2{Sender: integrityAddr(2), PublicKey: c.pub,
				AlgorithmID: types.AlgorithmDilithium5, KeyType: c.keyType})
			for name, err := range map[string]error{"v1": errV1, "v2": errV2} {
				if on && !errors.Is(err, types.ErrWeakPQCKey) {
					t.Errorf("%s %s switch on: got %v, want ErrWeakPQCKey", c.name, name, err)
				}
				if !on && err != nil {
					t.Errorf("%s %s switch off: historical behaviour changed: %v", c.name, name, err)
				}
			}
		}
	}
}

// A record that holds no usable key can be replaced by RegisterV2 from the
// switch; before it, and for any usable record, registration stays one-shot.
func TestRegistrationRepairPath(t *testing.T) {
	for _, on := range []bool{false, true} {
		var feats []string
		if on {
			feats = []string{types.FeaturePQCRegistrationIntegrity}
		}
		ctx, k := integrityKeeper(t, feats...)
		s := NewMsgServer(k)
		locked := integrityAddr(3)
		retired := [][]byte{types.RetiredKeyHash([]byte("old"))}
		if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: locked, KeyType: types.KeyTypeClassicalOnly,
			AlgorithmID: types.AlgorithmDilithium5, RetiredKeyHashes: retired}); err != nil {
			t.Fatal(err)
		}
		key := newMLDSAKey(t, k)
		repair := &types.MsgRegisterPQCKeyV2{Sender: locked, PublicKey: key.pub, AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}
		err := s.registerPQCKeyV2Impl(ctx, repair)
		if !on {
			if !errors.Is(err, types.ErrAccountAlreadyExists) {
				t.Fatalf("switch off: got %v, want ErrAccountAlreadyExists", err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("repair refused: %v", err)
		}
		got, _ := k.GetPQCAccount(ctx, locked)
		if !bytes.Equal(got.PublicKey, key.pub) || got.KeyType != types.KeyTypeHybrid || len(got.RetiredKeyHashes) != 1 {
			t.Fatalf("repaired record: %+v", got)
		}
		// Now usable: a second registration is refused again.
		other := newMLDSAKey(t, k)
		repair.PublicKey = other.pub
		if err := s.registerPQCKeyV2Impl(ctx, repair); !errors.Is(err, types.ErrAccountAlreadyExists) {
			t.Fatalf("overwrite of a usable record: got %v", err)
		}
		// The legacy message is not a repair path.
		if err := s.registerPQCKeyImpl(ctx, &types.MsgRegisterPQCKey{Sender: locked, DilithiumPubkey: other.pub, KeyType: types.KeyTypeHybrid}); !errors.Is(err, types.ErrAccountAlreadyExists) {
			t.Fatalf("legacy register over a record: got %v", err)
		}
	}
}

func TestProofOfPossession(t *testing.T) {
	for _, on := range []bool{false, true} {
		var feats []string
		if on {
			feats = []string{types.FeaturePQCRegistrationIntegrity}
		}
		ctx, k := integrityKeeper(t, feats...)
		s := NewMsgServer(k)
		key := newMLDSAKey(t, k)
		sender := integrityAddr(4)
		good := key.sign(t, k, types.ProofOfPossessionSignBytes(ctx.ChainID(), uint32(types.AlgorithmDilithium5), sender, key.pub))
		wrongAccount := key.sign(t, k, types.ProofOfPossessionSignBytes(ctx.ChainID(), uint32(types.AlgorithmDilithium5), integrityAddr(5), key.pub))

		msg := func(addr string, pop []byte) *types.MsgRegisterPQCKeyV2 {
			return &types.MsgRegisterPQCKeyV2{Sender: addr, PublicKey: key.pub, AlgorithmID: types.AlgorithmDilithium5,
				KeyType: types.KeyTypeHybrid, ProofOfPossession: pop}
		}
		err := s.registerPQCKeyV2Impl(ctx, msg(integrityAddr(6), wrongAccount))
		if on && !errors.Is(err, types.ErrInvalidProofOfPossession) {
			t.Fatalf("switch on, proof for another account: got %v", err)
		}
		if !on && err != nil {
			t.Fatalf("switch off, proof is not read: got %v", err)
		}
		if err := s.registerPQCKeyV2Impl(ctx, msg(sender, good)); err != nil {
			t.Fatalf("switch=%v valid proof: %v", on, err)
		}
		if err := s.registerPQCKeyV2Impl(ctx, msg(integrityAddr(7), nil)); err != nil {
			t.Fatalf("switch=%v no proof (optional in v3.2.3): %v", on, err)
		}
	}
}

func rotateMsg(t *testing.T, ctx sdk.Context, k Keeper, sender string, from, to mldsaKey) *types.MsgRotatePQCKey {
	bz := types.RotationSignBytes(ctx.ChainID(), uint32(types.AlgorithmDilithium5), sender, from.pub, to.pub)
	return &types.MsgRotatePQCKey{Sender: sender, OldPublicKey: from.pub, NewPublicKey: to.pub,
		OldSignature: from.sign(t, k, bz), NewSignature: to.sign(t, k, bz)}
}

// A->B->A makes the A->B message valid again. Before the switch the replay
// lands; from it the account may not return to A, so the cycle never forms.
func TestRotationReplayGuard(t *testing.T) {
	for _, on := range []bool{false, true} {
		var feats []string
		if on {
			feats = []string{types.FeaturePQCRotationReplayGuard}
		}
		ctx, k := integrityKeeper(t, feats...)
		s := NewMsgServer(k)
		sender := integrityAddr(8)
		a, b := newMLDSAKey(t, k), newMLDSAKey(t, k)
		if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: sender, PublicKey: a.pub,
			AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
			t.Fatal(err)
		}
		aToB := rotateMsg(t, ctx, k, sender, a, b)
		if err := s.rotatePQCKeyImpl(ctx, aToB); err != nil {
			t.Fatal(err)
		}
		err := s.rotatePQCKeyImpl(ctx, rotateMsg(t, ctx, k, sender, b, a))
		if !on {
			if err != nil {
				t.Fatalf("switch off: B->A: %v", err)
			}
			if err := s.rotatePQCKeyImpl(ctx, aToB); err != nil {
				t.Fatalf("switch off: the historical replay no longer lands: %v", err)
			}
			got, _ := k.GetPQCAccount(ctx, sender)
			if len(got.RetiredKeyHashes) != 0 {
				t.Fatal("switch off: the record changed shape")
			}
			continue
		}
		if !errors.Is(err, types.ErrPQCKeyReused) {
			t.Fatalf("switch on: return to a retired key: got %v", err)
		}
		got, _ := k.GetPQCAccount(ctx, sender)
		if !bytes.Equal(got.PublicKey, b.pub) || !got.HasRetiredKey(a.pub) {
			t.Fatalf("record after A->B: %+v", got)
		}
		// Replaying A->B itself fails: A is no longer the key on file.
		if err := s.rotatePQCKeyImpl(ctx, aToB); err == nil {
			t.Fatal("replay of A->B accepted")
		}
	}
}

func TestRotateRefusesDegenerateKey(t *testing.T) {
	ctx, k := integrityKeeper(t, types.FeaturePQCRegistrationIntegrity)
	s := NewMsgServer(k)
	sender := integrityAddr(9)
	a := newMLDSAKey(t, k)
	if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: sender, PublicKey: a.pub,
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
		t.Fatal(err)
	}
	weak := make([]byte, 2592)
	bz := types.RotationSignBytes(ctx.ChainID(), uint32(types.AlgorithmDilithium5), sender, a.pub, weak)
	msg := &types.MsgRotatePQCKey{Sender: sender, OldPublicKey: a.pub, NewPublicKey: weak,
		OldSignature: a.sign(t, k, bz), NewSignature: []byte{1}}
	if err := s.rotatePQCKeyImpl(ctx, msg); !errors.Is(err, types.ErrWeakPQCKey) {
		t.Fatalf("got %v, want ErrWeakPQCKey", err)
	}
}

func TestMigrationRetiresAndRefusesReuse(t *testing.T) {
	ctx, k := integrityKeeper(t, types.FeaturePQCRotationReplayGuard)
	s := NewMsgServer(k)
	sender := integrityAddr(10)
	a, b := newMLDSAKey(t, k), newMLDSAKey(t, k)
	if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: sender, PublicKey: b.pub,
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid,
		RetiredKeyHashes: [][]byte{types.RetiredKeyHash(a.pub)}}); err != nil {
		t.Fatal(err)
	}
	// A migration record from Dilithium-5 to itself stands in for a
	// governance migration; the guard runs before any signature check.
	if err := k.SetMigration(ctx, types.MigrationInfo{FromAlgorithmID: types.AlgorithmDilithium5, ToAlgorithmID: types.AlgorithmDilithium5}); err != nil {
		t.Fatal(err)
	}
	err := s.migratePQCKeyImpl(ctx, &types.MsgMigratePQCKey{Sender: sender, OldPublicKey: b.pub, NewPublicKey: a.pub,
		NewAlgorithmID: types.AlgorithmDilithium5, OldSignature: []byte{1}, NewSignature: []byte{1}})
	if !errors.Is(err, types.ErrPQCKeyReused) {
		t.Fatalf("migration to a retired key: got %v", err)
	}
	c := newMLDSAKey(t, k)
	bz := types.MigrationSignBytes(ctx.ChainID(), sender, uint32(types.AlgorithmDilithium5), uint32(types.AlgorithmDilithium5),
		ctx.BlockHeight(), b.pub, c.pub)
	if !k.ProtocolFeatureEnabled(ctx, types.FeaturePQCSignBytesV2) {
		bz = types.MigrationSignBytesLegacy(ctx.ChainID(), sender, uint32(types.AlgorithmDilithium5), uint32(types.AlgorithmDilithium5), ctx.BlockHeight())
	}
	if err := s.migratePQCKeyImpl(ctx, &types.MsgMigratePQCKey{Sender: sender, OldPublicKey: b.pub, NewPublicKey: c.pub,
		NewAlgorithmID: types.AlgorithmDilithium5, OldSignature: b.sign(t, k, bz), NewSignature: c.sign(t, k, bz)}); err != nil {
		t.Fatalf("migration to a fresh key: %v", err)
	}
	got, _ := k.GetPQCAccount(ctx, sender)
	if !got.HasRetiredKey(a.pub) || !got.HasRetiredKey(b.pub) || !bytes.Equal(got.PublicKey, c.pub) {
		t.Fatalf("record after migration: %+v", got)
	}
}

func TestAlgorithmGovernanceGuards(t *testing.T) {
	gov := govauth.Address()
	for _, on := range []bool{false, true} {
		var feats []string
		if on {
			feats = []string{types.FeaturePQCAlgorithmGovernanceGuards}
		}
		// Deprecating the only signature algorithm in favour of a KEM.
		ctx, k := integrityKeeper(t, feats...)
		s := NewMsgServer(k)
		err := s.deprecateAlgorithmImpl(ctx, &types.MsgDeprecateAlgorithm{Authority: gov,
			AlgorithmID: types.AlgorithmDilithium5, ReplacementAlgID: types.AlgorithmMLKEM1024, MigrationBlocks: 10})
		if on && !errors.Is(err, types.ErrInvalidAlgorithm) {
			t.Errorf("switch on: deprecate to a KEM: got %v", err)
		}
		if !on && err != nil {
			t.Errorf("switch off: deprecate: %v", err)
		}

		// Disabling the last signature algorithm.
		ctx, k = integrityKeeper(t, feats...)
		s = NewMsgServer(k)
		err = s.disableAlgorithmImpl(ctx, &types.MsgDisableAlgorithm{Authority: gov, AlgorithmID: types.AlgorithmDilithium5, Reason: "test"})
		if on && !errors.Is(err, types.ErrLastSignatureAlgorithm) {
			t.Errorf("switch on: disable the last signer: got %v", err)
		}
		if !on && err != nil {
			t.Errorf("switch off: disable: %v", err)
		}

		// Disabling the KEM is fine either way: a signer remains.
		ctx, k = integrityKeeper(t, feats...)
		s = NewMsgServer(k)
		if err := s.disableAlgorithmImpl(ctx, &types.MsgDisableAlgorithm{Authority: gov, AlgorithmID: types.AlgorithmMLKEM1024, Reason: "test"}); err != nil {
			t.Errorf("switch=%v disable KEM: %v", on, err)
		}
	}
}
