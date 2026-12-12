package types

// v3.2.9 fixes from the audit and review regression on v3.2.9 and the second bounty regression
// (QSR-REGRESSION-B.md). Below the v3.2.9 plan height every one is off, so
// history replays byte-identically on mainnet and on the public testnet.
const (
	// FeatureAMMWAPRangeGuard bounds the AMM end-of-block weighted average
	// price: a pool whose spot or average leaves a fixed range is skipped, and
	// each pool's refresh runs under a recover, so a decimal overflow can never
	// halt the chain.
	FeatureAMMWAPRangeGuard = "amm-wap-range-guard"

	// FeatureCrossVMHardenedBridgeBranch runs the callee of the hardened
	// (pre-ABI) cross-VM bridge path on its own cache branch, as the ABI path
	// does, so its write-backs cannot empty the StateDB snapshot stack.
	FeatureCrossVMHardenedBridgeBranch = "crossvm-hardened-bridge-branch"

	// FeatureStakingTierSettleWorkBound bounds the work of a staking tier
	// epoch settlement per block; a settlement with more locks than the bound
	// continues over the following blocks from a stored cursor.
	FeatureStakingTierSettleWorkBound = "stakingtier-settle-work-bound"

	// FeatureLightNodeHeartbeatCursor bounds the light node heartbeat grace
	// check per block with a round-robin cursor.
	FeatureLightNodeHeartbeatCursor = "lightnode-heartbeat-cursor"

	// FeatureMultilayerAnchorHeightMonotonic refuses a state anchor whose
	// layer height is not above the layer's latest anchor.
	FeatureMultilayerAnchorHeightMonotonic = "multilayer-anchor-height-monotonic"

	// FeatureSVMAddrMapPrune removes stale SVM address-map entries, a bounded
	// number per block (svm-address-audit F2).
	FeatureSVMAddrMapPrune = "svm-addr-map-prune"

	// FeaturePQCHybridEmbeddedKeyDegenerate refuses a hybrid signature whose
	// embedded public key is degenerate, with the check of
	// pqc-degenerate-key-refused.
	FeaturePQCHybridEmbeddedKeyDegenerate = "pqc-hybrid-embedded-key-degenerate"

	// FeatureAAAllowedDenomsCap caps the number of allowed denoms in an
	// abstract account spending rule.
	FeatureAAAllowedDenomsCap = "aa-allowed-denoms-cap"

	// FeatureSVMNestedFlatFee charges the SVM flat fee on SVM executions that
	// arrive nested (authz MsgExec, group proposals), which the ante handler
	// only charged on top-level messages (QSR-REGRESSION-B V2-3).
	FeatureSVMNestedFlatFee = "svm-nested-flat-fee"
)

// V329AuditFeatures are the v3.2.9 switches of the audit regression fixes.
var V329AuditFeatures = []string{
	FeatureAMMWAPRangeGuard,
	FeatureCrossVMHardenedBridgeBranch,
	FeatureStakingTierSettleWorkBound,
	FeatureLightNodeHeartbeatCursor,
	FeatureMultilayerAnchorHeightMonotonic,
	FeatureSVMAddrMapPrune,
	FeaturePQCHybridEmbeddedKeyDegenerate,
	FeatureAAAllowedDenomsCap,
	FeatureSVMNestedFlatFee,
}
