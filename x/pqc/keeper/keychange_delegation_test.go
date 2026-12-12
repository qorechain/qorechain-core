package keeper

import (
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"
	ethtypes "github.com/ethereum/go-ethereum/core/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// A post-quantum key change ends the EVM window and the
// EIP-7702 consent; from pqc-key-change-clears-evm-delegation it also
// removes the delegation designator the retired key authorised, even when no
// window or consent is left. Below the switch the designator stays (v3.2.8).
func TestKeyChangeClearsDelegation(t *testing.T) {
	for _, kind := range []string{"rotate", "migrate"} {
		for _, on := range []bool{false, true} {
			feats := []string{types.FeaturePQCRotationReplayGuard, types.FeaturePQCRotationEndsEVMConsent}
			if on {
				feats = append(feats, types.FeaturePQCKeyChangeClearsEVMDelegation)
			}
			ctx, k := integrityKeeper(t, feats...)
			code := newFakeCode()
			k.SetEVMCodeKeeper(code)
			s := NewMsgServer(k)
			sender := integrityAddr(31)
			addr, _ := sdk.AccAddressFromBech32(sender)
			evmAddr := common.BytesToAddress(addr)
			a, b := newMLDSAKey(t, k), newMLDSAKey(t, k)
			if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: sender, PublicKey: a.pub,
				AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
				t.Fatal(err)
			}
			// Installed delegation, no window and no consent left.
			code.code[evmAddr] = ethtypes.AddressToDelegation(common.HexToAddress(delegateHex))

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
			_, still := k.currentDelegation(ctx, evmAddr)
			cleared := false
			for _, e := range ctx.EventManager().Events() {
				if e.Type == "pqc_evm_delegation_cleared" {
					cleared = true
				}
			}
			if on && (still || !cleared || len(code.deleted) != 1) {
				t.Errorf("%s switch on: delegation still=%v event=%v deleted=%v", kind, still, cleared, code.deleted)
			}
			if !on && (!still || cleared || len(code.deleted) != 0) {
				t.Errorf("%s switch off: history changed: still=%v event=%v deleted=%v", kind, still, cleared, code.deleted)
			}
		}
	}

	// Contract code at the account is not a delegation and is never removed.
	ctx, k := integrityKeeper(t, types.FeaturePQCRotationReplayGuard, types.FeaturePQCRotationEndsEVMConsent,
		types.FeaturePQCKeyChangeClearsEVMDelegation)
	code := newFakeCode()
	k.SetEVMCodeKeeper(code)
	sender := integrityAddr(32)
	addr, _ := sdk.AccAddressFromBech32(sender)
	a, b := newMLDSAKey(t, k), newMLDSAKey(t, k)
	if err := k.SetPQCAccount(ctx, types.PQCAccountInfo{Address: sender, PublicKey: a.pub,
		AlgorithmID: types.AlgorithmDilithium5, KeyType: types.KeyTypeHybrid}); err != nil {
		t.Fatal(err)
	}
	code.code[common.BytesToAddress(addr)] = []byte{0x60, 0x00}
	if err := NewMsgServer(k).rotatePQCKeyImpl(ctx, rotateMsg(t, ctx, k, sender, a, b)); err != nil {
		t.Fatal(err)
	}
	if len(code.deleted) != 0 {
		t.Fatalf("contract code removed: %v", code.deleted)
	}
}
