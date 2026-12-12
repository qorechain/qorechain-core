package types

// v3.2.9, SVM hardening, second group. As in the first group, a switch here
// changes a consensus result that exists below the v3.2.9 plan height (a
// path v3.2.8 runs); every other fix of the group lives in v3.2.9-only code under
// the switches that code already has, or is node-local. Below the plan height
// the switch is off and the chain behaves byte for byte as before.
const (
	// FeatureSVMPDASearchPerAttempt: sol_try_find_program_address
	// charges each bump attempt before it runs and tries bumps 255 down to 1,
	// as Agave does: a search stops where the compute budget does (before,
	// up to 256 derivations ran and were charged after the search), and bump
	// 0 is never tried, as in Agave and Pubkey::try_find_program_address.
	// A search that completes costs the same units and finds the same
	// address as before.
	FeatureSVMPDASearchPerAttempt = "svm-pda-search-per-attempt"
)

// V329SVMR7Features are the switches of this file, enabled by the v3.2.9
// release handler.
var V329SVMR7Features = []string{
	FeatureSVMPDASearchPerAttempt,
}
