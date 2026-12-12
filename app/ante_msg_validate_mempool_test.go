package app

import (
	"errors"
	"testing"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	errortypes "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/cosmos/cosmos-sdk/x/authz"
	"github.com/cosmos/cosmos-sdk/x/group"

	aatypes "github.com/qorechain/qorechain-core/x/abstractaccount/types"
	pqctypes "github.com/qorechain/qorechain-core/x/pqc/types"
)

// The EVM window, EIP-7702 consent and abstract account
// execution messages have no ValidateBasic (adding one would change replay);
// their handlers refuse an invalid message only after the fee. The mempool now
// refuses it in CheckTx, through authz too; DeliverTx and simulation are
// untouched, and group proposals are not entered.
func TestMsgValidateMempoolDecorator(t *testing.T) {
	sender := sdk.AccAddress("sender______________").String()
	other := sdk.AccAddress("other_______________").String()
	grantee := sdk.AccAddress("grantee_____________")
	wrap := func(m sdk.Msg) sdk.Msg { e := authz.NewMsgExec(grantee, []sdk.Msg{m}); return &e }
	policy := sdk.AccAddress("group_policy________").String()
	groupProp := func(m sdk.Msg) sdk.Msg {
		p, err := group.NewMsgSubmitProposal(policy, []string{policy}, []sdk.Msg{m}, "", group.Exec_EXEC_TRY, "t", "s")
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	goodWindow := &pqctypes.MsgOpenEVMWindow{Sender: sender, Blocks: 10, MaxTxs: 1, MaxValue: math.NewInt(1)}
	badWindow := &pqctypes.MsgOpenEVMWindow{Sender: sender} // no bounds
	goodSend := &aatypes.MsgExecuteCosmos{Account: sender, To: other, Amount: sdk.NewCoins(sdk.NewInt64Coin("uqor", 1))}
	selfSend := &aatypes.MsgExecuteCosmos{Account: sender, To: sender, Amount: sdk.NewCoins(sdk.NewInt64Coin("uqor", 1))}
	zeroSend := &aatypes.MsgExecuteCosmos{Account: sender, To: other}
	goodEVM := &aatypes.MsgExecuteEVM{Account: sender, To: "0x000000000000000000000000000000000000dEaD", Value: "5"}
	negEVM := &aatypes.MsgExecuteEVM{Account: sender, Value: "-1"}
	badToEVM := &aatypes.MsgExecuteEVM{Account: sender, To: "nothex"}
	badClose := &pqctypes.MsgCloseEVMWindow{Sender: "x"}
	badClear := &pqctypes.MsgClearEVMDelegation{Sender: "x"}
	badConsent := &pqctypes.MsgAuthorizeEVMDelegation{Sender: sender}

	checkTx := sdk.Context{}.WithIsCheckTx(true)
	for _, c := range []struct {
		name     string
		msgs     []sdk.Msg
		ctx      sdk.Context
		simulate bool
		admits   bool
	}{
		{"valid window", []sdk.Msg{goodWindow}, checkTx, false, true},
		{"window without bounds", []sdk.Msg{badWindow}, checkTx, false, false},
		{"valid AA send", []sdk.Msg{goodSend}, checkTx, false, true},
		{"AA self send", []sdk.Msg{selfSend}, checkTx, false, false},
		{"AA empty amount", []sdk.Msg{zeroSend}, checkTx, false, false},
		{"valid AA EVM", []sdk.Msg{goodEVM}, checkTx, false, true},
		{"AA EVM negative value", []sdk.Msg{negEVM}, checkTx, false, false},
		{"AA EVM bad destination", []sdk.Msg{badToEVM}, checkTx, false, false},
		{"close, bad sender", []sdk.Msg{badClose}, checkTx, false, false},
		{"clear, bad sender", []sdk.Msg{badClear}, checkTx, false, false},
		{"consent, invalid", []sdk.Msg{badConsent}, checkTx, false, badConsent.Validate() == nil},
		{"invalid, in authz", []sdk.Msg{wrap(badWindow)}, checkTx, false, false},
		{"invalid, in nested authz", []sdk.Msg{wrap(wrap(selfSend))}, checkTx, false, false},
		{"invalid, in a group proposal", []sdk.Msg{groupProp(badWindow)}, checkTx, false, true},
		{"invalid, ReCheckTx", []sdk.Msg{badWindow}, checkTx.WithIsReCheckTx(true), false, false},
		{"invalid, simulate", []sdk.Msg{badWindow}, checkTx, true, true},
		{"invalid, DeliverTx", []sdk.Msg{badWindow, selfSend}, sdk.Context{}, false, true},
	} {
		n := 0
		_, err := NewMsgValidateMempoolDecorator().AnteHandle(c.ctx, &memTx{msgs: c.msgs}, c.simulate, reached(&n))
		if c.admits && (err != nil || n != 1) {
			t.Errorf("%s: err %v, next reached %d times; want admitted", c.name, err, n)
		}
		if !c.admits && (!errors.Is(err, errortypes.ErrInvalidRequest) || n != 0) {
			t.Errorf("%s: err %v, next reached %d times; want ErrInvalidRequest", c.name, err, n)
		}
	}
}
