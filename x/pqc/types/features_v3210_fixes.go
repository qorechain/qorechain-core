package types

// v3.2.10 consensus fixes. Below the v3.2.10 plan height every one of them is
// off, so history replays byte-identically on mainnet and on the public
// testnet; each switch reads the protocol-feature record off the gas meter, so
// gas below the plan height is unchanged too.
const (
	// FeaturePQCKeyRegistrationOwnMessage makes the post-quantum key
	// registration and management messages (MsgRegisterPQCKey,
	// MsgRegisterPQCKeyV2, MsgRotatePQCKey, MsgMigratePQCKey,
	// MsgRegisterKEMKey, MsgRemoveKEMKey) count only as one of the
	// transaction's own top-level messages, signed by the account they name.
	// A copy of one dispatched by an x/group proposal, authz, a contract or
	// any other module is refused: the key an account authenticates with is
	// chosen by that account's own signature, never by a policy or a contract
	// acting in its name.
	FeaturePQCKeyRegistrationOwnMessage = "pqc-key-registration-own-message"

	// FeatureRDKQLedgerWithdrawalIndexOnce records, for a qledger-v1 rollup,
	// every global withdrawal index the chain has paid and refuses to pay the
	// same index again, whatever batch, leaf or proof the second claim comes
	// with. qledger indices are global to the rollup, so one index is one
	// withdrawal.
	FeatureRDKQLedgerWithdrawalIndexOnce = "rdk-qledger-withdrawal-index-once"

	// FeatureRDKPostRollupDataTxVisible accepts MsgPostRollupData only where
	// its bytes are in a transaction a watcher can read: as a top-level
	// message, inside an authz MsgExec, or in an x/group proposal's
	// execution. A post dispatched by a contract, a precompile, a governance
	// proposal or any other module is refused, since it would enter the
	// rollup's inbox without appearing in any transaction body.
	FeatureRDKPostRollupDataTxVisible = "rdk-post-rollup-data-tx-visible"

	// FeatureMultilayerAnchorPossessionProven makes multilayer state anchors
	// verify only against a creator key whose possession was proven on
	// registration (possession_proven). A key registered without a proof
	// could be someone else's public key.
	FeatureMultilayerAnchorPossessionProven = "multilayer-anchor-possession-proven"

	// FeatureAASpendingLimitDecimal reads every per-denom spending limit as a
	// plain base-10 integer, and refuses a new rule whose limit is not one
	// (digits only, no sign, no leading zero, no base prefix or separator).
	// Before it a limit was parsed with base detection, so "0100" meant 64
	// and "0x10" meant 16.
	FeatureAASpendingLimitDecimal = "aa-spending-limit-decimal"

	// FeatureAAAuthenticatorExpiryFuture refuses an authenticator whose
	// expiry is not after the block time it is registered at.
	FeatureAAAuthenticatorExpiryFuture = "aa-authenticator-expiry-future"

	// FeatureGasAbstractionUniqueDenoms refuses a fee-token configuration that
	// lists the same denom more than once; the conversion reads only the
	// first entry, so the others were dead configuration.
	FeatureGasAbstractionUniqueDenoms = "gasabstraction-unique-denoms"

	// FeaturePQCVerifyEmptyMessage lets the pqcVerify precompile verify a
	// signature over an empty message, which the library refused before
	// (it was handed no message buffer at all).
	FeaturePQCVerifyEmptyMessage = "pqc-verify-empty-message"

	// FeatureEVMGlobalMinGasPriceScaled compares an EVM transaction's fee
	// with the global minimum gas price converted to the EVM's 18-decimal
	// representation, the one the fee is in. Before it the floor was applied
	// 10^12 times too low; it was masked as long as the base fee, which is
	// at least the minimum gas price, applies.
	FeatureEVMGlobalMinGasPriceScaled = "evm-global-min-gas-price-scaled"
)

// V3210FixFeatures are the v3.2.10 switches of the bug-bounty fixes.
var V3210FixFeatures = []string{
	FeaturePQCKeyRegistrationOwnMessage,
	FeatureRDKQLedgerWithdrawalIndexOnce,
	FeatureRDKPostRollupDataTxVisible,
	FeatureMultilayerAnchorPossessionProven,
	FeatureAASpendingLimitDecimal,
	FeatureAAAuthenticatorExpiryFuture,
	FeatureGasAbstractionUniqueDenoms,
	FeaturePQCVerifyEmptyMessage,
	FeatureEVMGlobalMinGasPriceScaled,
}
