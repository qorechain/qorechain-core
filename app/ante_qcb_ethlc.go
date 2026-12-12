package app

import (
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"

	bridgetypes "github.com/qorechain/qorechain-core/x/bridge/types"
)

// QCBEthUpdateCapDecorator counts every MsgUpdateEthLightClient of a
// transaction against the per-block light-client update cap, in the ante,
// after the fee and the signatures are settled. Ante
// writes are kept when a message fails, so a refused update counts as well,
// which the keeper alone could not do (its writes roll back with the failed
// message). Runs in CheckTx and DeliverTx alike; below the qcb-routes switch
// it is not in the chain (featureGatedDecorators).
//
// Bridge messages cannot travel inside authz MsgExec (QCB-WIRE-SPEC 5), so
// only top-level messages are counted.
type QCBEthUpdateCapDecorator struct {
	count func(ctx sdk.Context, n int) error
}

func NewQCBEthUpdateCapDecorator(count func(sdk.Context, int) error) QCBEthUpdateCapDecorator {
	return QCBEthUpdateCapDecorator{count: count}
}

func (d QCBEthUpdateCapDecorator) AnteHandle(ctx sdk.Context, tx sdk.Tx, simulate bool, next sdk.AnteHandler) (sdk.Context, error) {
	if d.count == nil {
		return next(ctx, tx, simulate)
	}
	n := 0
	for _, m := range tx.GetMsgs() {
		if _, ok := m.(*bridgetypes.MsgUpdateEthLightClient); ok {
			n++
		}
	}
	if n > 0 {
		if err := d.count(ctx, n); err != nil {
			return ctx, err
		}
	}
	return next(ctx, tx, simulate)
}

// qcbEthUpdateCounter is implemented by the full build's bridge keeper.
type qcbEthUpdateCounter interface {
	QCBEthCountUpdates(ctx sdk.Context, n int) error
}

// qcbEthUpdateCounterFor resolves, once at startup, the count that
// QCBEthUpdateCapDecorator runs. The public build's stub keeper has no cap and
// gets nil (the decorator then passes; that build has no QCB handlers). The
// full build must reach the cap: a keeper that lacks the method panics here
// instead of letting every update through (the cap was silently
// skipped because the app adapter lacked QCBEthCountUpdates).
func qcbEthUpdateCounterFor(k any, fullBuild bool) func(sdk.Context, int) error {
	if c, ok := k.(qcbEthUpdateCounter); ok {
		return c.QCBEthCountUpdates
	}
	if fullBuild {
		panic(fmt.Sprintf("bridge keeper %T has no QCBEthCountUpdates: the light-client update cap would not be counted", k))
	}
	return nil
}
