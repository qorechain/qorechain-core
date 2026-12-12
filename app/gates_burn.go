package app

import (
	burnkeeper "github.com/qorechain/qorechain-core/x/burn/keeper"
	pqctypes "github.com/qorechain/qorechain-core/x/pqc/types"
)

// wireBurnGates connects the x/burn behaviour switches to the
// protocol-feature record. Each answers per block from state, so every node
// switches at the same height and blocks below it replay the earlier code.
func (app *QoreChainApp) wireBurnGates() {
	burnkeeper.StakerShareToStakersEnabled = app.feature(pqctypes.FeatureBurnStakerShareToStakers)
	// EVM-lane transactions count toward the milestone burns from the EVM ante
	// parity switch (app/ante.go); from the same switch a tier whose burn
	// failed is retried instead of skipped.
	burnkeeper.MilestoneRetryEnabled = app.feature(pqctypes.FeatureEVMAnteParity)
	burnkeeper.RecordPruningEnabled = app.feature(pqctypes.FeatureBurnRecordPruning)
	burnkeeper.FailedTxBurnEnabled = app.feature(pqctypes.FeatureBurnFailedTx)
	// A stranded-share release is also bounded by the
	// distribution module's live surplus.
	burnkeeper.ReleaseLiveSurplusBoundEnabled = app.feature(pqctypes.FeatureBurnReleaseLiveSurplusBound)
}
