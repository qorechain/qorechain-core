package app

import (
	errorsmod "cosmossdk.io/errors"

	sdk "github.com/cosmos/cosmos-sdk/types"
	errortypes "github.com/cosmos/cosmos-sdk/types/errors"

	aatypes "github.com/qorechain/qorechain-core/x/abstractaccount/types"
	pqctypes "github.com/qorechain/qorechain-core/x/pqc/types"
)

// statelessValidator is a message with a stateless Validate() that its
// handler applies, but no ValidateBasic.
type statelessValidator interface {
	Validate() error
}

// MsgValidateMempoolDecorator refuses into this node's mempool a message
// whose own stateless Validate() fails: MsgOpenEVMWindow,
// MsgCloseEVMWindow, MsgAuthorizeEVMDelegation, MsgClearEVMDelegation and the
// abstract account MsgExecuteEVM / MsgExecuteCosmos. These messages have no
// ValidateBasic, and adding one would run in block execution and change how
// history replays; their handlers apply the same checks, after the fee is
// paid. So the check is made here, in CheckTx only: DeliverTx and simulation
// are untouched, it reads no state and consumes no gas, and it needs no
// protocol feature.
//
// It never refuses what execution would admit: each Validate() mirrors a
// check its handler makes on every path. It looks into authz MsgExec (an
// inner failure fails the transaction) but not into group proposals (a
// proposal that fails to execute does not fail its submission).
type MsgValidateMempoolDecorator struct{}

func NewMsgValidateMempoolDecorator() MsgValidateMempoolDecorator {
	return MsgValidateMempoolDecorator{}
}

// mempoolValidated returns msg as a statelessValidator when it is one of the
// messages this decorator checks.
func mempoolValidated(msg sdk.Msg) (statelessValidator, bool) {
	switch m := msg.(type) {
	case *pqctypes.MsgOpenEVMWindow:
		return *m, true
	case *pqctypes.MsgCloseEVMWindow:
		return *m, true
	case *pqctypes.MsgAuthorizeEVMDelegation:
		return *m, true
	case *pqctypes.MsgClearEVMDelegation:
		return *m, true
	case *aatypes.MsgExecuteEVM:
		return *m, true
	case *aatypes.MsgExecuteCosmos:
		return *m, true
	}
	return nil, false
}

func (d MsgValidateMempoolDecorator) AnteHandle(ctx sdk.Context, tx sdk.Tx, simulate bool, next sdk.AnteHandler) (sdk.Context, error) {
	if !ctx.IsCheckTx() || simulate {
		return next(ctx, tx, simulate)
	}
	err := walkMempoolMsgs(tx.GetMsgs(), "message validation", false, func(msg sdk.Msg) error {
		v, ok := mempoolValidated(msg)
		if !ok {
			return nil
		}
		if err := v.Validate(); err != nil {
			return errorsmod.Wrapf(errortypes.ErrInvalidRequest, "%s: %v", sdk.MsgTypeURL(msg), err)
		}
		return nil
	})
	if err != nil {
		return ctx, err
	}
	return next(ctx, tx, simulate)
}
