package app

import (
	"fmt"

	bridgetypes "github.com/qorechain/qorechain-core/x/bridge/types"
)

// bankWiredReporter is implemented by the full build's bridge keeper adapter
// and AppModule (BankKeeperWired); the community stub implements neither.
type bankWiredReporter interface{ BankKeeperWired() bool }

// assertBridgeBankWired refuses to build the app when the bridge keeper, or
// the copy of it the bridge AppModule took when the module manager was built,
// has no bank keeper. The QCB value
// paths fail closed without one, so a wiring-order mistake would otherwise
// show up only as every bridge message failing on a live node; here it stops
// the node at start, before any block.
func (app *QoreChainApp) assertBridgeBankWired() {
	if r, ok := app.BridgeKeeper.(bankWiredReporter); ok && !r.BankKeeperWired() {
		panic("bridge: the bridge keeper has no bank keeper (SetBankKeeper must run before the module manager is built)")
	}
	if app.ModuleManager == nil {
		return
	}
	m, ok := app.ModuleManager.Modules[bridgetypes.ModuleName]
	if !ok {
		return
	}
	if r, ok := m.(bankWiredReporter); ok && !r.BankKeeperWired() {
		panic(fmt.Sprintf("bridge: the bridge module's keeper copy (%T) has no bank keeper: "+
			"SetBankKeeper must run before NewBridgeAppModule", m))
	}
}
