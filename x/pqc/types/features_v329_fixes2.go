package types

// v3.2.9 consensus fixes from the 2026-11-16 security status (second batch).
// Below the v3.2.9 plan height both are off, so history replays
// byte-identically on mainnet and on the public testnet.
const (
	// FeatureReputationGovParticipationQuorum makes reputation scoring v2
	// count, in a validator's governance participation window, only the
	// proposals whose final tally reached quorum. Before it
	// every proposal whose voting period ended added a mark for every bonded
	// validator, so about ten refundable junk proposals (deposits are refunded
	// on a quorum failure while burn_vote_quorum is false) flushed a
	// non-voting validator's window to zero and lowered its composite score,
	// which feeds the gov-qdrw-tally weight once the QDRW configuration is
	// enabled. A proposal that did not reach quorum leaves every window as it
	// was; its vote marks are still consumed.
	FeatureReputationGovParticipationQuorum = "reputation-gov-participation-quorum"

	// FeaturePQCKeyChangeClearsEVMDelegation makes a post-quantum key change
	// (rotation, migration, or the repair of an unusable record) also remove
	// an installed EIP-7702 delegation designator from the account, as
	// MsgClearEVMDelegation does, with event pqc_evm_delegation_cleared and
	// reason key_change. Before it the change ended the EVM
	// window and the pending consent but left the delegation the retired key
	// had authorised, and the next window re-armed it. Only a delegation
	// designator is removed, never contract code. It acts only where the key
	// change already ends the EVM consent (pqc-rotation-ends-evm-consent,
	// pqc-registration-ends-evm-consent).
	FeaturePQCKeyChangeClearsEVMDelegation = "pqc-key-change-clears-evm-delegation"
)

// V329Fix2Features are the v3.2.9 switches for the second batch of the
// 2026-11 bug-bounty consensus fixes.
var V329Fix2Features = []string{
	FeatureReputationGovParticipationQuorum,
	FeaturePQCKeyChangeClearsEVMDelegation,
}
