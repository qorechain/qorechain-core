package keeper

import (
	"bytes"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// The registration repair of a
// classical_only record removes the delegation from the switch; a rotation
// that is refused (wrong old key, a thief holding only another PQC key, a
// forged new-key signature) removes nothing and leaves window and consent.
func TestEVMKeyChangeDelegationNegativePaths(t *testing.T) {
	all := []string{types.FeaturePQCRegistrationIntegrity, types.FeaturePQCRotationReplayGuard,
		types.FeaturePQCRotationEndsEVMConsent, types.FeaturePQCRegistrationEndsEVMConsent,
		types.FeaturePQCKeyChangeClearsEVMDelegation}

	// Repair: classical_only record, delegation installed, repaired with a
	// real key: delegation, window and consent all end.
	for _, on := range []bool{false, true} {
		feats := all[:4]
		if on {
			feats = all
		}
		ctx, k := integrityKeeper(t, feats...)
		code := newFakeCode()
		k.SetEVMCodeKeeper(code)
		locked := sdk.AccAddress(bytes.Repeat([]byte{0x61}, 20))
		evmAddr := common.BytesToAddress(locked)
		if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: locked.String(), KeyType: types.KeyTypeClassicalOnly,
			AlgorithmID: types.AlgorithmDilithium5}); err != nil {
			t.Fatal(err)
		}
		code.code[evmAddr] = ethtypes.AddressToDelegation(common.HexToAddress(delegateHex))
		key := newMLDSAKey(t, k)
		if err := NewMsgServer(k).registerPQCKeyV2Impl(ctx, &types.MsgRegisterPQCKeyV2{Sender: locked.String(),
			PublicKey: key.pub, AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
			t.Fatalf("repair: %v", err)
		}
		_, still := k.currentDelegation(ctx, evmAddr)
		if on == still {
			t.Errorf("repair switch=%v: delegation still installed=%v", on, still)
		}
	}

	// Refused rotations change nothing.
	ctx, k := integrityKeeper(t, all...)
	code := newFakeCode()
	k.SetEVMCodeKeeper(code)
	s := NewMsgServer(k)
	sender := integrityAddr(41)
	addr, _ := sdk.AccAddressFromBech32(sender)
	evmAddr := common.BytesToAddress(addr)
	a, b, thief := newMLDSAKey(t, k), newMLDSAKey(t, k), newMLDSAKey(t, k)
	if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: sender, PublicKey: a.pub,
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
		t.Fatal(err)
	}
	code.code[evmAddr] = ethtypes.AddressToDelegation(common.HexToAddress(delegateHex))
	if err := k.SetEVMDelegationConsent(ctx, addr, types.EVMDelegationConsent{Delegate: delegateHex, ExpiryHeight: 100}); err != nil {
		t.Fatal(err)
	}
	bad := map[string]*types.MsgRotatePQCKey{
		"thief's own key as the old key": rotateMsg(t, ctx, k, sender, thief, b),
	}
	forged := rotateMsg(t, ctx, k, sender, a, b)
	forged.NewSignature = append([]byte(nil), forged.NewSignature...)
	forged.NewSignature[0] ^= 0xff
	bad["forged new-key signature"] = forged
	noOld := rotateMsg(t, ctx, k, sender, a, b)
	noOld.OldSignature = nil
	bad["no old-key signature (classical key alone)"] = noOld
	for name, msg := range bad {
		if err := s.rotatePQCKeyImpl(ctx, msg); err == nil {
			t.Fatalf("%s: rotation accepted", name)
		}
		if _, still := k.currentDelegation(ctx, evmAddr); !still || len(code.deleted) != 0 {
			t.Fatalf("%s: a refused rotation removed the delegation", name)
		}
		if _, ok := k.GetEVMDelegationConsent(ctx, addr); !ok {
			t.Fatalf("%s: a refused rotation ended the consent", name)
		}
	}
}
