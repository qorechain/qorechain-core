package types

// v3.2.9 consensus fixes from the 2026-11-16 security status (third batch). Below the v3.2.9 plan height both are off, so
// history replays byte-identically on mainnet and on the public testnet.
const (
	// FeatureBurnReleaseLiveSurplusBound makes MsgReleaseStrandedRewards
	// refuse an amount above what the distribution module holds beyond what it
	// owes at execution time (its uqor balance minus outstanding rewards and
	// the community pool it holds, the ClaimsOwed formula of the v3.2.3
	// correction), as well as above the recorded reserve.
	// Before it only the recorded reserve was checked, so a reserve that
	// exceeded the live surplus (a genesis import, or a future snapshot error)
	// let a passed proposal release coins that back delegators' rewards.
	FeatureBurnReleaseLiveSurplusBound = "burn-release-live-surplus-bound"

	// FeatureAMMStablePoolEqualDecimals makes MsgCreatePool refuse a
	// stable_swap pool whose two denominations both have bank metadata with a
	// known number of decimals and the numbers differ. The
	// StableSwap invariant is computed on base units, so such a pool (uqor, 6
	// decimals, against an 18-decimal token) prices the pair far from the
	// human 1:1 its depositor intended and passive liquidity providers lose
	// to arbitrage. Constant-product pools, stable pools of equal decimals and
	// pairs whose decimals are not known are created as before; existing pools
	// are not touched.
	FeatureAMMStablePoolEqualDecimals = "amm-stable-pool-equal-decimals"
)

// V329Fix3Features are the v3.2.9 switches for the third batch of the
// 2026-11 bug-bounty consensus fixes.
var V329Fix3Features = []string{
	FeatureBurnReleaseLiveSurplusBound,
	FeatureAMMStablePoolEqualDecimals,
}
