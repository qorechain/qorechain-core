package pqc

import (
	"testing"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// evm-window-crossvm-bridge: an unscoped window refuses an EVM transaction
// addressed to the cross-VM bridge precompile (0x0901), a window that lists
// it admits it. Below the switch the unscoped window admits it as before.
func TestCrossVMBridgeNeedsTheWindowListing(t *testing.T) {
	base := []string{types.FeatureEVMPQCAuthorisationWindow, types.FeatureEVMPQCWindowTargets,
		types.FeatureEVMPrecompileWindowScope}
	bridge := types.EVMCrossVMBridgePrecompile

	off := newEnv7702(t, base...)
	if err, _ := off.run(off.dynTx(off.sponsor, addrPtr(bridge), stakingDelegateCall), false); err != nil {
		t.Fatalf("switch off: an unscoped window refused the bridge: %v", err)
	}

	on := newEnv7702(t, append(base, types.FeatureEVMWindowCrossVMBridge)...)
	if err, _ := on.run(on.dynTx(on.sponsor, addrPtr(bridge), stakingDelegateCall), false); err == nil ||
		!types.ErrEVMWindowExhausted.Is(err) {
		t.Fatalf("switch on: an unscoped window admitted the bridge: %v", err)
	}
	if w, _ := on.k.GetEVMWindow(on.ctx, accOf(on.sponsor)); w.UsedTxs != 0 {
		t.Fatalf("a refused transaction charged the window: %+v", w)
	}

	listed := newEnv7702(t, append(base, types.FeatureEVMWindowCrossVMBridge)...)
	listed.scopeWindow(listed.sponsor, false, bridge.Hex())
	if err, _ := listed.run(listed.dynTx(listed.sponsor, addrPtr(bridge), stakingDelegateCall), false); err != nil {
		t.Fatalf("a window listing the bridge refused it: %v", err)
	}

	stakingOnly := newEnv7702(t, append(base, types.FeatureEVMWindowCrossVMBridge)...)
	stakingOnly.scopeWindow(stakingOnly.sponsor, false, types.EVMStakingPrecompile.Hex())
	if err, _ := stakingOnly.run(stakingOnly.dynTx(stakingOnly.sponsor, addrPtr(bridge), stakingDelegateCall), false); err == nil {
		t.Fatal("a window listing only staking admitted the bridge")
	}
}
