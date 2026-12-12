package types

// v3.2.9 consensus fixes from the 2026-11-15 bug-bounty re-verification.
// Below the v3.2.9 plan height both are off, so history replays
// byte-identically on mainnet and on the public testnet.
const (
	// FeatureStakingTierUnlockEarlySelfBondFloor refuses a MsgUnlockEarly on
	// a validator operator's own delegation to its own validator when the
	// early-unlock penalty would leave that self-bond above zero but under
	// the 100,000 QOR operating floor (duplicate 0807). The
	// penalty is unbonded through the staking keeper, not the staking message
	// server, so the admission rule that refuses the same remainder for
	// MsgUndelegate and MsgBeginRedelegate never saw it, and the SDK's own
	// jail compares only with MinSelfDelegation (1 uqor on mainnet). Before
	// it an operator at the floor could lock its self-bond, unlock early and
	// keep signing on 95% of the floor. The operator delegates a top-up first
	// or waits for the lock to end. Every other early unlock is unchanged.
	FeatureStakingTierUnlockEarlySelfBondFloor = "stakingtier-unlock-early-self-bond-floor"

	// FeatureReputationGovParticipationComplete makes reputation scoring v2
	// keep every governance participation and slash of a validator that has
	// no reputation record yet. The epoch rescore reads the
	// validator's stored participation window when it computes the
	// contribution score, so a proposal settled before the validator's first
	// record counts (before it a new record started at the neutral 0.5 until
	// the next proposal ended, and that score feeds the gov-qdrw-tally
	// weight), and a slash creates the record it is counted on (before it the
	// count was dropped). Records are not created anywhere else: a validator
	// with no record keeps the neutral weight the tally gives it until its
	// first rescore.
	FeatureReputationGovParticipationComplete = "reputation-gov-participation-complete"
)

// V329FixFeatures are the v3.2.9 switches for the 2026-11-15 bug-bounty
// consensus fixes.
var V329FixFeatures = []string{
	FeatureStakingTierUnlockEarlySelfBondFloor,
	FeatureReputationGovParticipationComplete,
}
