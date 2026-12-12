package types

// v3.2.9, SVM hardening, third group. As in the earlier groups, a switch here
// changes a consensus result that exists below the v3.2.9 plan height (a path
// v3.2.5..v3.2.8 runs, or the runtime's results); every other fix of the group
// lives in v3.2.9-only code under the switches it already has, or is
// node-local. Below the plan height both switches are off and the chain
// behaves byte for byte as before.
const (
	// FeatureSVMComputeBudgetAtCall: the compute
	// budget of a metered run is sized from the gas left at the moment the
	// runtime is called, after every serialization and admission charge
	// (before, it was sized before the serialization charge, so a run could
	// be handed more units than its gas still paid and fail only after
	// running them); the crypto surcharge slack is derived from that same
	// budget, and a run whose gas pays no unit is out of gas before it runs.
	// Inside a Solana transaction the instruction trace room travels with
	// the compute unit limit (it was dropped, so every instruction saw the
	// room of one).
	FeatureSVMComputeBudgetAtCall = "svm-compute-budget-at-call"

	// FeatureSVMRuntimeWorkSurcharge: the runtime work that
	// Agave's compute units under-price on the validator machine class is
	// surcharged as gas only, like the crypto surcharge (same slack, same
	// bound by the gas at the call): every memory copy by its bytes, the
	// hash syscalls per slice, a CPI by the caller input it walks, and the
	// first load of a callee by the work of loading and verifying it (a
	// verified callee is then reused for the rest of the run). Compute units
	// and what programs see are unchanged. Rides on
	// svm-crypto-syscall-surcharge.
	//
	// Every
	// CPI account meta is surcharged by its work too, and the upgradeable loader prices the verification of the code it
	// installs by its calls on every install that is not prepaid, and beyond
	// what the Writes prepaid on the first, deciding the verdict on the code
	// alone so it does not depend on the program data's room.
	FeatureSVMRuntimeWorkSurcharge = "svm-runtime-work-surcharge"
)

// V329SVMR8Features are the switches of this file, enabled by the v3.2.9
// release handler.
var V329SVMR8Features = []string{
	FeatureSVMComputeBudgetAtCall,
	FeatureSVMRuntimeWorkSurcharge,
}
