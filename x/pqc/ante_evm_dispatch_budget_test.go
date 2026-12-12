package pqc

import (
	"context"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	evmtypes "github.com/cosmos/evm/x/vm/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// The EVM-lane decorator records, next to the mark, how many MsgEthereumTx the
// transaction carries at top level (evm-dispatch-top-level-only): the context
// the messages run in admits exactly that many executions of the handler,
// whether or not the window itself is switched on.
func TestEVMWindowDecoratorRecordsTheTopLevelBudget(t *testing.T) {
	ctx := sdk.Context{}.WithContext(context.Background())
	tx := fakeTx{msgs: []sdk.Msg{&evmtypes.MsgEthereumTx{}, &banktypes.MsgSend{}, &evmtypes.MsgEthereumTx{}}}
	for _, simulate := range []bool{true, false} {
		var got sdk.Context
		_, err := NewEVMWindowDecorator(&windowKeeper{featureOn: false}, nil).AnteHandle(ctx, tx, simulate,
			func(c sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) { got = c; return c, nil })
		if err != nil {
			t.Fatal(err)
		}
		if !types.EVMLaneAnteRan(got) {
			t.Fatal("the context is not marked")
		}
		if !types.TakeEVMLaneDispatch(got) || !types.TakeEVMLaneDispatch(got) || types.TakeEVMLaneDispatch(got) {
			t.Fatalf("simulate=%v: the budget is not the two top-level MsgEthereumTx", simulate)
		}
	}
	if types.TakeEVMLaneDispatch(ctx) {
		t.Fatal("a context the decorator never saw has a budget")
	}
}
