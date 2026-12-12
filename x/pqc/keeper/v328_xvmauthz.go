package keeper

import (
	sdkmath "cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/ethereum/go-ethereum/common"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// AdmitCrossVMEVMCall decides a cross-VM call into the EVM that runs as
// account without account having sent it (an authz grant exercised by
// someone else; FeatureCrossVMOnBehalfEVMWindow). It is the window's rule
// for an account whose code acts in someone else's execution, applied before
// the call runs:
//   - the account holds a usable post-quantum key;
//   - it has a window that is live at this height with a transaction left;
//   - the window's scope admits a call to `to` carrying dataLen bytes of
//     calldata (toHasCode: `to` carries code): native_only admits none,
//     allowed_targets must list it, and a value-moving precompile (the
//     cross-VM bridge included) only when listed.
//
// With charge set it then uses one of the window's transactions, as the
// settlement charges a delegated account that acted. What the call moves of
// the account's native value is bounded in frame and charged by the
// settlement, which the caller arranges by marking the run
// (types.WithEVMSenderSettled). Reads and the charge are off the gas meter,
// like the settlement's.
func (k Keeper) AdmitCrossVMEVMCall(ctx sdk.Context, account sdk.AccAddress, to common.Address, dataLen int, toHasCode bool, charge bool) error {
	free := ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	addr := account.String()
	if !k.EVMLaneKey(free, addr) {
		return types.ErrNoEVMWindow.Wrapf("account %s has no usable registered post-quantum key", addr)
	}
	w, found := k.GetEVMWindow(free, account)
	if !found {
		return types.ErrNoEVMWindow.Wrapf("account %s has no open EVM authorisation window", addr)
	}
	height := uint64(ctx.BlockHeight())
	if !w.IsLive(height, sdkmath.ZeroInt()) {
		blocks, txs, value := w.Remaining(height)
		return types.ErrEVMWindowExhausted.Wrapf(
			"the EVM authorisation window for %s admits nothing more (remaining: %d blocks, %d transactions, %s uqor)",
			addr, blocks, txs, value)
	}
	bridgeRule := k.ProtocolFeatureEnabled(free, types.FeatureEVMWindowCrossVMBridge)
	if err := w.CheckValueMovingPrecompileWith(&to, bridgeRule); err != nil {
		return types.ErrEVMWindowExhausted.Wrapf("the EVM authorisation window for %s does not admit this call: %s", addr, err)
	}
	if err := w.CheckScope(types.EVMWindowCall{To: &to, DataLen: dataLen, ToHasCode: toHasCode}); err != nil {
		return types.ErrEVMWindowExhausted.Wrapf("the EVM authorisation window for %s does not admit this call: %s", addr, err)
	}
	if !charge {
		return nil
	}
	w.UsedTxs++
	if err := k.SetEVMWindow(free, account, w); err != nil {
		return err
	}
	k.emitEVMWindowUsed(free, account, w, sdkmath.ZeroInt(), types.EVMWindowUsedSourceCrossVM)
	return nil
}
