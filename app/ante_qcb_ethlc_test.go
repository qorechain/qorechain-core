package app

import (
	"errors"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"

	bridgetypes "github.com/qorechain/qorechain-core/x/bridge/types"
)

// The ante counts every MsgUpdateEthLightClient of a transaction and refuses the transaction when the per-block count is full.
func TestQCBEthUpdateCapDecorator(t *testing.T) {
	var got []int
	full := false
	d := NewQCBEthUpdateCapDecorator(func(_ sdk.Context, n int) error {
		got = append(got, n)
		if full {
			return errors.New("at most 4 light-client updates per block")
		}
		return nil
	})
	reached := false
	next := func(ctx sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) { reached = true; return ctx, nil }
	upd := &bridgetypes.MsgUpdateEthLightClient{}
	other := &bridgetypes.MsgQCBProveDeposit{}
	if _, err := d.AnteHandle(sdk.Context{}, msgsTx{msgs: []sdk.Msg{upd, other, upd}}, false, next); err != nil || !reached || len(got) != 1 || got[0] != 2 {
		t.Fatalf("%v %v %v", err, reached, got)
	}
	reached, got = false, nil
	if _, err := d.AnteHandle(sdk.Context{}, msgsTx{msgs: []sdk.Msg{other}}, false, next); err != nil || !reached || len(got) != 0 {
		t.Fatal("a tx without updates must not be counted")
	}
	full, reached = true, false
	if _, err := d.AnteHandle(sdk.Context{}, msgsTx{msgs: []sdk.Msg{upd}}, false, next); err == nil || reached {
		t.Fatal("a full block must refuse the update before its messages run")
	}
	if _, err := NewQCBEthUpdateCapDecorator(nil).AnteHandle(sdk.Context{}, msgsTx{msgs: []sdk.Msg{upd}}, false, next); err != nil {
		t.Fatal("nil counter must pass")
	}
}

type qcbCounterKeeper struct{ n int }

func (k *qcbCounterKeeper) QCBEthCountUpdates(_ sdk.Context, n int) error { k.n += n; return nil }

// The cap is resolved at startup: the full build panics when its bridge
// keeper cannot count updates, so the cap can never fail open again.
func TestQCBEthUpdateCounterFor(t *testing.T) {
	k := &qcbCounterKeeper{}
	f := qcbEthUpdateCounterFor(k, true)
	if f == nil || f(sdk.Context{}, 3) != nil || k.n != 3 {
		t.Fatal("a keeper with the method must be counted")
	}
	if qcbEthUpdateCounterFor(struct{}{}, false) != nil {
		t.Fatal("the public stub keeper gets no counter")
	}
	defer func() {
		if recover() == nil {
			t.Fatal("the full build must refuse to start without the counter")
		}
	}()
	qcbEthUpdateCounterFor(struct{}{}, true)
}
