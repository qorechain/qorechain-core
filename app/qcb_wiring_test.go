package app

import (
	"context"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"

	bridgetypes "github.com/qorechain/qorechain-core/x/bridge/types"
)

type qcbPoolKeeper struct {
	got   bridgetypes.CommunityPoolFunder
	names []string
}

func (k *qcbPoolKeeper) SetCommunityPoolFunder(f bridgetypes.CommunityPoolFunder) { k.got = f }

func (k *qcbPoolKeeper) SetModuleAccounts(names []string) { k.names = names }

type qcbPool struct{}

func (qcbPool) FundCommunityPool(context.Context, sdk.Coins, sdk.AccAddress) error { return nil }

// The community-pool wiring is resolved at startup: a keeper with the method
// is wired (full build), the public stub keeper is skipped, and a full-build
// keeper without it refuses to start. That the full build's real keeper (the
// bridge keeper adapter) has the method is checked in the proprietary tree
// (x/bridge TestKeeperAdapterCarriesAppWiring) and by app startup itself.
func TestWireQCBCommunityPool(t *testing.T) {
	k := &qcbPoolKeeper{}
	wireQCBCommunityPool(k, qcbPool{}, true)
	if k.got == nil {
		t.Fatal("full build: the keeper was not wired")
	}
	wireQCBCommunityPool(struct{}{}, qcbPool{}, false) // public build: no panic
	defer func() {
		if recover() == nil {
			t.Fatal("full build: a keeper without SetCommunityPoolFunder must panic")
		}
	}()
	wireQCBCommunityPool(struct{}{}, qcbPool{}, true)
}

// The module account names reach the bridge keeper, svm
// included; a full-build keeper without the setter refuses to start.
func TestWireQCBModuleAccounts(t *testing.T) {
	k := &qcbPoolKeeper{}
	wireQCBModuleAccounts(k, moduleAccountNames(moduleAccPerms), true)
	has := map[string]bool{}
	for _, n := range k.names {
		has[n] = true
	}
	for _, want := range []string{"svm", "bridge", "distribution", "fee_collector"} {
		if !has[want] {
			t.Fatalf("module account %s not passed to the bridge", want)
		}
	}
	wireQCBModuleAccounts(struct{}{}, nil, false) // public build: no panic
	defer func() {
		if recover() == nil {
			t.Fatal("full build: a keeper without SetModuleAccounts must panic")
		}
	}()
	wireQCBModuleAccounts(struct{}{}, nil, true)
}
