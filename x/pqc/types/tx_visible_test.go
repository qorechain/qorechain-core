package types

import (
	"testing"

	storetypes "cosmossdk.io/store/types"
	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/x/authz"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

// A message is visible when it is, by value, a top-level message, the
// message a group execution runs, or carried by an authz MsgExec that is
// itself visible (at any depth). An equal copy is not.
func TestIsTxVisibleMessage(t *testing.T) {
	ctx := testutil.DefaultContext(storetypes.NewKVStoreKey("v"), storetypes.NewTransientStoreKey("tv"))
	a, b := sdk.AccAddress([]byte("tx-visible-test-a---")), sdk.AccAddress([]byte("tx-visible-test-b---"))
	post := banktypes.NewMsgSend(a, b, sdk.NewCoins(sdk.NewInt64Coin("uqor", 1)))
	copyOf := *post
	inner := authz.NewMsgExec(b, []sdk.Msg{post})
	outer := authz.NewMsgExec(a, []sdk.Msg{&inner})

	if IsTxVisibleMessage(ctx, post) {
		t.Fatal("visible with no transaction context")
	}
	if !IsTxVisibleMessage(WithTopLevelMessages(ctx, []sdk.Msg{post}), post) {
		t.Fatal("top-level message not visible")
	}
	if IsTxVisibleMessage(WithTopLevelMessages(ctx, []sdk.Msg{post}), &copyOf) {
		t.Fatal("an equal copy is visible")
	}
	if !IsTxVisibleMessage(WithTopLevelMessages(ctx, []sdk.Msg{&outer}), post) {
		t.Fatal("message two authz levels down not visible")
	}
	if !IsTxVisibleMessage(WithGroupExecMessage(ctx, &inner), post) {
		t.Fatal("message in a group-executed authz exec not visible")
	}
	if IsTxVisibleMessage(WithGroupExecMessage(ctx, &copyOf), post) {
		t.Fatal("a group context for another message makes this one visible")
	}
}
