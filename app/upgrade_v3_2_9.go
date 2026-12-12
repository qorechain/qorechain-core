package app

import (
	"context"

	upgradetypes "cosmossdk.io/x/upgrade/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/module"

	pqctypes "github.com/qorechain/qorechain-core/x/pqc/types"
)

// upgradeV3_2_9 is the v3.2.9 release handler. It runs once, at the plan
// height, on every node and enables the release's switches. It first refuses
// unless v3.2.8 is in the chain's state (requirePriorRelease). It changes no
// SVM params: the lane stays closed on mainnet by the compile-time switch and
// on the public testnet until governance opens it (svm-lane-governed), and
// the custody cap set by v3.2.8 stays as it is. It then makes every module
// account in the permission table exist as a module account.
func (app *QoreChainApp) upgradeV3_2_9(ctx context.Context, _ upgradetypes.Plan, fromVM module.VersionMap) (module.VersionMap, error) {
	sdkCtx := sdk.UnwrapSDKContext(ctx)
	// v3.2.9 builds on v3.2.8 (its SVM authorisation rules, the consent
	// own-message rule, the mempool and determinism fixes). Without it the
	// handler refuses, which halts at the plan height on recoverable terms
	// (upgrade_prior.go).
	if err := app.requirePriorRelease(sdkCtx, UpgradeNameV3_2_8, pqctypes.ReleaseV3_2_8ProtocolFeatures); err != nil {
		return fromVM, err
	}
	for _, f := range pqctypes.ReleaseV3_2_9ProtocolFeatures {
		if err := app.PQCKeeper.EnableProtocolFeature(sdkCtx, f); err != nil {
			return fromVM, err
		}
	}
	// svm-upgradeable-loader: programs deployed before move into the
	// loader's layout (ProgramData at the loader PDA, authority the deployer).
	if err := app.upgradeV3_2_9SVMLoaderPrograms(sdkCtx); err != nil {
		return fromVM, err
	}
	// canonical-message-addresses: records stored under the upper-case form of
	// an address (PQC accounts, stakingtier locks, license grants) are moved to
	// or merged into their canonical form (full build keeper steps).
	if c, ok := app.PQCKeeper.(interface{ CanonicalizeStoredAddresses(sdk.Context) int }); ok {
		if n := c.CanonicalizeStoredAddresses(sdkCtx); n > 0 {
			sdkCtx.Logger().Info("v3.2.9: PQC records canonicalised", "count", n)
		}
	}
	if c, ok := app.StakingTierKeeper.(interface{ CanonicalizeLockAddresses(sdk.Context) int }); ok {
		if n := c.CanonicalizeLockAddresses(sdkCtx); n > 0 {
			sdkCtx.Logger().Info("v3.2.9: stakingtier locks canonicalised", "count", n)
		}
	}
	if c, ok := app.LicenseKeeper.(interface{ CanonicalizeGrantees(sdk.Context) int }); ok {
		if n := c.CanonicalizeGrantees(sdkCtx); n > 0 {
			sdkCtx.Logger().Info("v3.2.9: license grants canonicalised", "count", n)
		}
	}
	// Post-quantum records holding a key-encapsulation key as their signing
	// key (written before registration refused that) are put in the
	// repairable form, so the account can register a signing key and an
	// export of the chain imports (pqcKEMSigningQuarantine).
	if q, ok := app.PQCKeeper.(pqcKEMSigningQuarantine); ok {
		n, err := q.QuarantineKEMSigningRecords(sdkCtx)
		if err != nil {
			return fromVM, err
		}
		if n > 0 {
			sdkCtx.Logger().Info("v3.2.9: post-quantum records with a KEM signing key quarantined", "count", n)
		}
	}
	// Every module account in the table exists as a module
	// account from the plan height, the cross-VM escrow included, whatever
	// was planted at its address (upgrade_v3_2_9_qsr.go).
	if err := app.upgradeV3_2_9ModuleAccounts(sdkCtx); err != nil {
		return fromVM, err
	}
	// The EVM module's active_static_precompiles in the EIP-55 form its
	// keeper matches (evm-precompile-addresses-canonical); wired by the full
	// build, nil otherwise.
	if UpgradeV329CanonicalPrecompiles != nil {
		if err := UpgradeV329CanonicalPrecompiles(app, sdkCtx); err != nil {
			return fromVM, err
		}
	}
	// wasm-instantiate-config-narrow-only stops a creator from reopening a
	// code the v3.2.5 step closed from this height on; a code reopened by its
	// creator before it is closed again here (the v3.2.5 step once more:
	// every code not stored by governance whose permission is not Nobody).
	// A read of the public testnet on 2026-11-16 found none: its six open
	// codes are governance's, which the step leaves alone. A non-governance
	// code governance itself reopened before this height would be closed
	// too and is reopened by governance again. Mainnet has no codes.
	reopened := openUnreviewedWasmCodes(sdkCtx, &app.WasmKeeper)
	if err := closeUnreviewedWasmCodes(sdkCtx, &app.WasmKeeper); err != nil {
		return fromVM, err
	}
	// Contracts instantiated from such a code while it was
	// open survive the re-close; each is named in an event for governance.
	v325Height, _ := app.UpgradeKeeper.GetDoneHeight(sdkCtx, UpgradeNameV3_2_5)
	reportWasmWindowContracts(sdkCtx, &app.WasmKeeper, v325Height, reopened)
	// QCB: params and the four routes, all pending with both directions
	// closed. Opening a route is a later governance (or timelocked admin)
	// change, one route at a time.
	if err := app.BridgeKeeper.QCBUpgrade(sdkCtx); err != nil {
		return fromVM, err
	}
	// lightnode-reward-streaming: the reserved light node pool is released
	// back into distribution and active nodes are credited for the time the
	// monthly cap was live (upgrade_v3_2_9_lnreward.go).
	if err := app.upgradeLightnodeRewardStreaming(sdkCtx); err != nil {
		return fromVM, err
	}
	// Cross-VM test rounds: legacy bridge operations and queued SVM calls
	// left over at the plan height (upgrade_v3_2_9_xvm.go).
	app.upgradeV3_2_9XVM(sdkCtx)
	// svm-account-owner-index: last, after every migration of the release
	// that writes SVM accounts (upgrade_v3_2_9_svm_rpc.go).
	if err := app.upgradeV3_2_9SVMOwnerIndex(sdkCtx); err != nil {
		return fromVM, err
	}
	return mergeMissingModuleVersions(fromVM, app.ModuleManager.GetVersionMap()), nil
}

// svmLoaderMigrator is implemented by the full SVM keeper.
type svmLoaderMigrator interface {
	MigrateProgramsToLoaderV329(ctx sdk.Context) (int, error)
}

// upgradeV3_2_9SVMLoaderPrograms moves every program deployed before
// svm-upgradeable-loader into the upgradeable loader's layout, so from the plan
// height every program is upgraded, given a new authority or closed only
// through the loader, by its recorded authority's signature
// (FeatureSVMUpgradeableLoader). A chain with no program writes nothing; the
// stub keeper of a build without SVM has no programs.
func (app *QoreChainApp) upgradeV3_2_9SVMLoaderPrograms(ctx sdk.Context) error {
	m, ok := app.SVMKeeper.(svmLoaderMigrator)
	if !ok || !app.PQCKeeper.ProtocolFeatureEnabled(ctx, pqctypes.FeatureSVMUpgradeableLoader) {
		return nil
	}
	moved, err := m.MigrateProgramsToLoaderV329(ctx)
	if err != nil {
		return err
	}
	if moved > 0 {
		app.Logger().Info("v3.2.9: SVM programs moved to the upgradeable loader", "count", moved)
	}
	return nil
}

// pqcKEMSigningQuarantine is implemented by the full build's PQC keeper: the
// v3.2.9 step that puts every record holding a key-encapsulation key as its
// signing key into the repairable form (classical only, no key; the ML-KEM key
// kept in the KEM registry where valid and none is published).
type pqcKEMSigningQuarantine interface {
	QuarantineKEMSigningRecords(ctx sdk.Context) (int, error)
}

// UpgradeV329CanonicalPrecompiles rewrites the EVM module's stored precompile
// list in the checksummed form at the v3.2.9 plan height. Set by the full
// build (the patched EVM keeper has the method).
var UpgradeV329CanonicalPrecompiles func(app *QoreChainApp, ctx sdk.Context) error
