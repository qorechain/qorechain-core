package app

import (
	"fmt"

	bridgetypes "github.com/qorechain/qorechain-core/x/bridge/types"
)

// qcbCommunityPoolSetter is implemented by the full build's bridge keeper.
type qcbCommunityPoolSetter interface {
	SetCommunityPoolFunder(bridgetypes.CommunityPoolFunder)
}

// wireQCBCommunityPool gives the bridge keeper the distribution keeper for
// MsgQCBSweepFees. It is resolved once at startup, like the
// light-client update cap (qcbEthUpdateCounterFor): the public build's stub
// keeper has no QCB handlers and is skipped; a full-build keeper without the
// method panics here instead of leaving the community-pool sweep unwired
// without a trace.
func wireQCBCommunityPool(k any, pool bridgetypes.CommunityPoolFunder, fullBuild bool) {
	if s, ok := k.(qcbCommunityPoolSetter); ok {
		s.SetCommunityPoolFunder(pool)
		return
	}
	if fullBuild {
		panic(fmt.Sprintf("bridge keeper %T has no SetCommunityPoolFunder: MsgQCBSweepFees could not reach the community pool", k))
	}
}

// qcbModuleAccountsSetter is implemented by the full build's bridge keeper.
type qcbModuleAccountsSetter interface {
	SetModuleAccounts(names []string)
}

// wireQCBModuleAccounts gives the bridge keeper every module account name of
// the permission table, none of which may be the QCB fee collector (Svm is receivable, so the blocked-address check alone let it
// through). Resolved once at startup like wireQCBCommunityPool: the full
// build panics if its keeper cannot take them (the keeper itself refuses
// every fee collector until it has them).
func wireQCBModuleAccounts(k any, names []string, fullBuild bool) {
	if s, ok := k.(qcbModuleAccountsSetter); ok {
		s.SetModuleAccounts(names)
		return
	}
	if fullBuild {
		panic(fmt.Sprintf("bridge keeper %T has no SetModuleAccounts: the QCB fee collector rule would not know the module accounts", k))
	}
}
