package types

// v3.2.9 switch for the lock end (reports
// 09:00-11:30). Below the v3.2.9 plan height it is off, so history replays
// byte-identically on mainnet and on the public testnet.
const (
	// FeatureStakingTierLockEndClamped makes MsgLockDelegation end a new lock
	// with stakingtier types.LockEndClamped: the same day and time, months
	// calendar months later, or the last day of the target month when that day
	// does not exist in it. Before it the end was types.LockEnd
	// (time.AddDate), which rolls such a day into the following month, so a
	// lock made on the 29th to 31st could end up to three days late (August 31
	// plus 6 months was March 3). Locks made before the switch keep the end
	// they were given (their stored end_time and expiry-queue key are not
	// touched), and genesis validation accepts an end of either formula.
	FeatureStakingTierLockEndClamped = "stakingtier-lockend-clamped"
)

// V329LockEndFeatures are the v3.2.9 switches of the staking-tier lock end
// fix.
var V329LockEndFeatures = []string{
	FeatureStakingTierLockEndClamped,
}
