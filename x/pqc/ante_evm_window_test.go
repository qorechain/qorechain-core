package pqc

import (
	"context"
	"testing"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	evmtypes "github.com/cosmos/evm/x/vm/types"
	"github.com/ethereum/go-ethereum/common"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// windowKeeper answers the decorator with a fixed feature state and records
// whether the window path was reached at all.
type windowKeeper struct {
	featureOn bool
	consulted bool
}

func (k *windowKeeper) HasPQCAccount(sdk.Context, string) bool { k.consulted = true; return false }
func (k *windowKeeper) GetEVMWindow(sdk.Context, sdk.AccAddress) (types.EVMAuthWindow, bool) {
	k.consulted = true
	return types.EVMAuthWindow{}, false
}
func (k *windowKeeper) ConsumeEVMWindow(sdk.Context, sdk.AccAddress, sdkmath.Int) error {
	k.consulted = true
	return nil
}
func (k *windowKeeper) ConsumeEVMDelegationConsent(sdk.Context, sdk.AccAddress, common.Address) error {
	k.consulted = true
	return nil
}
func (k *windowKeeper) ProtocolFeatureEnabled(_ sdk.Context, name string) bool {
	return k.featureOn && name == types.FeatureEVMPQCAuthorisationWindow
}

// THE STAGING RULE. This release ships the EVM-lane window with its refusal
// switched off: below the protocol feature the decorator admits every EVM
// transaction without consulting the keeper at all, so wallets see the lane
// exactly as before. The moment a release handler switches the feature on,
// the same binary refuses. Both halves are pinned here because the difference
// between them is one line, and that line is the whole decision.
func TestEVMWindowRefusalWaitsForTheProtocolFeature(t *testing.T) {
	ctx := sdk.Context{}.WithContext(context.Background())
	tx := fakeTx{msgs: []sdk.Msg{&evmtypes.MsgEthereumTx{}}} // no established sender

	off := &windowKeeper{featureOn: false}
	reached := false
	_, err := NewEVMWindowDecorator(off, nil).AnteHandle(ctx, tx, false,
		func(c sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) { reached = true; return c, nil })
	if err != nil || !reached || off.consulted {
		t.Fatalf("feature off: want pass-through without consulting the keeper; err=%v reached=%v consulted=%v",
			err, reached, off.consulted)
	}

	on := &windowKeeper{featureOn: true}
	reached = false
	_, err = NewEVMWindowDecorator(on, nil).AnteHandle(ctx, tx, false,
		func(c sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) { reached = true; return c, nil })
	if err == nil || reached {
		t.Fatalf("feature on: the window path must run and refuse an unestablished sender; err=%v reached=%v", err, reached)
	}
}
