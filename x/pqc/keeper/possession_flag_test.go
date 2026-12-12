package keeper

import (
	"bytes"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

func storedRecord(ctx sdk.Context, k Keeper, addr string) []byte {
	return ctx.KVStore(k.storeKey).Get(accountKey(addr))
}

func possession(t *testing.T, ctx sdk.Context, k Keeper, addr string) bool {
	t.Helper()
	acct, found := k.GetPQCAccount(ctx, addr)
	if !found {
		t.Fatalf("no record for %s", addr)
	}
	return acct.PossessionProven
}

// pqc-possession-flag: a valid proof sets possession_proven, a registration
// without one leaves it false (also when it replaces a repairable record),
// and rotation and migration, which verify the new key's signature, set it.
// Below the switch no record carries the field at all.
func TestPossessionFlag(t *testing.T) {
	for _, on := range []bool{false, true} {
		feats := []string{types.FeaturePQCRegistrationIntegrity, types.FeaturePQCRotationReplayGuard, types.FeaturePQCSignBytesV2}
		if on {
			feats = append(feats, types.FeaturePQCPossessionFlag)
		}
		ctx, k := integrityKeeper(t, feats...)
		s := NewMsgServer(k)

		// Registration with a valid proof.
		key := newMLDSAKey(t, k)
		withPoP := integrityAddr(0x51)
		pop := key.sign(t, k, types.ProofOfPossessionSignBytes(ctx.ChainID(), uint32(types.AlgorithmDilithium5), withPoP, key.pub))
		if err := s.registerPQCKeyV2Impl(ctx, &types.MsgRegisterPQCKeyV2{Sender: withPoP, PublicKey: key.pub,
			AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid, ProofOfPossession: pop}); err != nil {
			t.Fatal(err)
		}
		if got := possession(t, ctx, k, withPoP); got != on {
			t.Fatalf("switch=%v: registration with a proof recorded %v", on, got)
		}
		if !on && bytes.Contains(storedRecord(ctx, k, withPoP), []byte("possession_proven")) {
			t.Fatal("below the switch a record carries possession_proven")
		}

		// Registration without a proof: optional, and recorded as unproven.
		key2 := newMLDSAKey(t, k)
		noPoP := integrityAddr(0x52)
		if err := s.registerPQCKeyV2Impl(ctx, &types.MsgRegisterPQCKeyV2{Sender: noPoP, PublicKey: key2.pub,
			AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
			t.Fatalf("switch=%v: registration without a proof refused: %v", on, err)
		}
		if possession(t, ctx, k, noPoP) {
			t.Fatal("registration without a proof recorded possession")
		}
		if bytes.Contains(storedRecord(ctx, k, noPoP), []byte("possession_proven")) {
			t.Fatal("an unproven record carries the field; it must be omitted while false")
		}

		// Rotation proves the new key.
		key3 := newMLDSAKey(t, k)
		if err := s.rotatePQCKeyImpl(ctx, rotateMsg(t, ctx, k, noPoP, key2, key3)); err != nil {
			t.Fatal(err)
		}
		if got := possession(t, ctx, k, noPoP); got != on {
			t.Fatalf("switch=%v: rotation recorded %v", on, got)
		}

		// A repairable record replaced without a proof starts unproven, even
		// if the record it replaces said otherwise.
		locked := integrityAddr(0x53)
		if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: locked, KeyType: types.KeyTypeClassicalOnly,
			AlgorithmID: types.AlgorithmDilithium5, PossessionProven: true}); err != nil {
			t.Fatal(err)
		}
		key4 := newMLDSAKey(t, k)
		if err := s.registerPQCKeyV2Impl(ctx, &types.MsgRegisterPQCKeyV2{Sender: locked, PublicKey: key4.pub,
			AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
			t.Fatal(err)
		}
		if possession(t, ctx, k, locked) {
			t.Fatal("a key that changed without a proof kept possession_proven")
		}

		// The account query reports the flag.
		res, err := NewQueryServer(k).Account(ctx, &types.QueryAccountRequest{Address: withPoP})
		if err != nil {
			t.Fatal(err)
		}
		if res.Account.PossessionProven != on {
			t.Fatalf("switch=%v: query says %v", on, res.Account.PossessionProven)
		}
	}
}
