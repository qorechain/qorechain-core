package types

// v3.2.9, the economic residual of the independent SVM authorisation review
// Below the v3.2.9 plan height the switch is off
// and the chain behaves byte for byte as before.
const (
	// FeatureSVMSolanaSignedCarrierBound bounds what the carrier of a Solana
	// transaction may cost its fee payer by a number the fee payer signed:
	// the Solana fee of its own transaction, the base fee per signature plus
	// the prioritization fee (ComputeBudget SetComputeUnitLimit x
	// SetComputeUnitPrice, Solana's own arithmetic).
	//
	// With svm-solana-carrier-surcharge alone the payer put up a hold of up
	// to the carrier's whole fee (5 QOR at the 50,000,000 gas bound), which
	// the relayer's limit decided, and got back what a successful execution
	// did not use: the payer could lose a hold it never signed for,
	// and the relayer, which planned the limit from a preflight, could be
	// left out of pocket by a payer that made execution cheaper after the
	// preflight. Consensus cannot tell an honest plan from an
	// inflated one; the payer's signature can.
	//
	// With the switch, at admission:
	//   - the fee payer pays its carrier's fee, at most the fee its Solana
	//     transaction signed (base + priority fee): max(base fee, carrier
	//     fee). A carrier costing more than the signed fee is refused in the
	//     ante handler, before anything moves (whatever gas limit and fee the
	//     relayer, or anyone re-wrapping the bytes, chose). The carrier's fee
	//     counts only up to its gas limit at the fee rate, as the surcharge's
	//     hold does: a carrier too small to run the
	//     transaction costs the payer no more than that small carrier, and a
	//     fee above its gas at the rate is not covered and refused;
	//   - the part of the priority fee the carrier does not need is not
	//     charged (a wallet may sign a generous price: it pays the carrier);
	//   - no hold, no settlement: nothing the payer does after the relayer's
	//     preflight changes what the relayer receives, and nothing the relayer
	//     does makes the payer pay more than it signed. The relayer receives
	//     at least its carrier's fee (never out of pocket); a failed
	//     transaction pays its carrier as a failed Solana transaction pays
	//     its fee.
	// The charge is the Solana fee everywhere it is reported (the window's
	// value bound, the transaction record's fee). A transaction without a
	// ComputeBudget price signs the base fee only, so its carrier must fit
	// in the base fee (a wallet's default transfer does; an account
	// allocation or a program deploy carries a SetComputeUnitPrice, which
	// the RPC gateway names exactly when it is missing). The Fees sysvar
	// (lamports per signature) is unchanged. Needs svm-solana-carrier-surcharge
	// (one Solana transaction and nothing else per carrier; the switch
	// applies only together with it), svm-solana-carrier-base-fee and
	// svm-solana-compute-budget.
	FeatureSVMSolanaSignedCarrierBound = "svm-solana-signed-carrier-bound"
)

// V329SVMSignedBoundFeatures are the switches of this file, enabled by the
// v3.2.9 release handler.
var V329SVMSignedBoundFeatures = []string{
	FeatureSVMSolanaSignedCarrierBound,
}
