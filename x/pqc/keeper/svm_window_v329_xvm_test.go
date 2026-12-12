package keeper

import (
	"errors"
	"testing"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// svm-window-own-message (v3.2.9 cross-VM hardening): the SVM window messages
// take the EVM window messages' signer path. A copy of the account's message
// dispatched while the account is a verified outer signer of the transaction
// (a contract holding its grant, say) is refused; its own top-level message
// is accepted.
func TestSVMWindow_OwnMessageLikeTheEVMWindow(t *testing.T) {
	addr := windowAddr()
	for _, on := range []bool{false, true} {
		ctx, k := setupKeeper(t)
		enable(t, ctx, k, types.FeatureSVMPQCWindow, types.FeaturePQCConsentOuterSigner, types.FeaturePQCConsentOwnMessage)
		if on {
			enable(t, ctx, k, types.FeatureSVMWindowOwnMessage)
		}
		register(t, ctx, k, addr)
		s := NewMsgServer(k)
		signed := types.WithVerifiedOuterSigner(ctx, addr)

		open := openSVM(addr, svmKey(1))
		_, err := s.OpenSVMWindow(signed, open)
		if on && !errors.Is(err, types.ErrSignerNotPQCVerified) {
			t.Fatalf("dispatched open accepted with the switch on: %v", err)
		}
		if !on && err != nil {
			t.Fatalf("below the switch the outer-signer rule alone admits it: %v", err)
		}
		closeMsg := &types.MsgCloseSVMWindow{Sender: addr.String()}
		_, err = s.CloseSVMWindow(signed, closeMsg)
		if on && !errors.Is(err, types.ErrSignerNotPQCVerified) {
			t.Fatalf("dispatched close accepted with the switch on: %v", err)
		}
		if !on {
			continue
		}
		// The account's own top-level messages.
		if _, err := s.OpenSVMWindow(types.WithTopLevelMessages(signed, []sdk.Msg{open}), open); err != nil {
			t.Fatalf("own open refused: %v", err)
		}
		if _, err := s.CloseSVMWindow(types.WithTopLevelMessages(signed, []sdk.Msg{closeMsg}), closeMsg); err != nil {
			t.Fatalf("own close refused: %v", err)
		}
		// The outer-signer floor still holds with a top-level message.
		open2 := openSVM(addr, svmKey(2))
		if _, err := s.OpenSVMWindow(types.WithTopLevelMessages(ctx, []sdk.Msg{open2}), open2); !errors.Is(err, types.ErrSignerNotPQCVerified) {
			t.Fatalf("top level without the PQC signature: %v", err)
		}
	}
}

// The on-behalf budget (svm-execute-on-behalf-window): opened with
// the window, charged separately from the ed25519 key's budget.
func TestSVMWindow_OnBehalfBudgetSeparate(t *testing.T) {
	addr := windowAddr()
	ctx, k := setupKeeper(t)
	enable(t, ctx, k, types.FeatureSVMPQCWindow)
	register(t, ctx, k, addr)
	open := openSVM(addr, svmKey(1))
	fifty := sdkmath.NewInt(50)
	open.OnBehalfMaxTxs, open.OnBehalfMaxValue = 2, &fifty
	if _, err := NewMsgServer(k).OpenSVMWindow(types.WithVerifiedOuterSigner(ctx, addr), open); err != nil {
		t.Fatal(err)
	}
	if err := k.ChargeSVMWindowOnBehalfTx(ctx, addr); err != nil {
		t.Fatal(err)
	}
	if err := k.ChargeSVMWindowOnBehalfValue(ctx, addr, sdkmath.NewInt(50)); err != nil {
		t.Fatal(err)
	}
	if err := k.ChargeSVMWindowOnBehalfValue(ctx, addr, sdkmath.NewInt(1)); !errors.Is(err, types.ErrSVMWindowExhausted) {
		t.Fatalf("over the on-behalf value: %v", err)
	}
	if err := k.ChargeSVMWindowOnBehalfTx(ctx, addr); err != nil {
		t.Fatal(err)
	}
	if err := k.ChargeSVMWindowOnBehalfTx(ctx, addr); !errors.Is(err, types.ErrSVMWindowExhausted) {
		t.Fatalf("third on-behalf execution: %v", err)
	}
	w, _ := k.GetSVMWindow(ctx, addr)
	if w.UsedTxs != 0 || !w.UsedValue.IsZero() || w.OnBehalfUsedTxs != 2 || !w.OnBehalfUsed().Equal(sdkmath.NewInt(50)) {
		t.Fatalf("budgets mixed: %+v", w)
	}
	// The key's budget is untouched and still spendable.
	if err := k.ChargeSVMWindowTx(ctx, addr, sdkmath.NewInt(1), "sig"); err != nil {
		t.Fatalf("key budget: %v", err)
	}
	// A window opened without an on-behalf budget admits none.
	open2 := openSVM(addr, svmKey(2))
	if _, err := NewMsgServer(k).OpenSVMWindow(types.WithVerifiedOuterSigner(ctx, addr), open2); err != nil {
		t.Fatal(err)
	}
	if err := k.ChargeSVMWindowOnBehalfTx(ctx, addr); !errors.Is(err, types.ErrSVMWindowExhausted) {
		t.Fatalf("no on-behalf budget: %v", err)
	}
}
