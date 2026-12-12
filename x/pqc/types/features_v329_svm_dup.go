package types

// v3.2.9, SVM authorisation fixes. Below the v3.2.9 plan
// height both switches are off and the chain behaves byte for byte as before.
const (
	// FeatureSVMSolanaDuplicateAccounts gives MsgSolanaTransaction Solana's
	// duplicate-account semantics: one instruction may name the same account
	// key index more than once (an ATA create whose payer is the wallet, a
	// loader instruction whose payer is the authority, Anchor accounts that
	// repeat). The transaction's keys stay unique (static keys, and static
	// against looked-up keys), so every position of one account carries that
	// key's own signer and writable flags; a looked-up key never signs.
	//
	// The runtime turns the positions into ONE account (flags the union of the
	// positions, never more than the transaction grants) plus a position map,
	// and every rule (frame, callee and caller rules, conservation, realloc
	// room, the keeper's result check) runs over the unique accounts. A
	// Solana-ABI program reads Solana's duplicate entries and its entrypoint
	// aliases the AccountInfos (one lamports and data view); a native program
	// runs on per-position copies folded back into one account (conflicting
	// writes refused); a legacy-ABI program is refused, so existing programs
	// are unchanged. A cross-program invocation from a Solana-ABI program may
	// name an account twice under the same rules, its merged privileges
	// bounded by the caller's. MsgExecuteProgram and the relayed and cross-VM
	// paths keep svm-unique-account-metas. Needs svm-solana-program-abi and
	// svm-cpi-callee-rules.
	FeatureSVMSolanaDuplicateAccounts = "svm-solana-duplicate-accounts"

	// FeatureSVMSolanaFeeRoundUp rounds the Solana fee UP to whole uqor
	// everywhere it becomes uqor: the charge to an SVM window, the fee the
	// relayer receives (and so what counts toward the carrier rule), and the
	// debit of a Solana-key fee payer's store lamports (a whole uqor's worth
	// of lamports, so custody still pays the relayer exactly what left the
	// store). Before it each was lamports / 1000, truncated, which charged a
	// window and paid a relayer up to 999 lamports less than the fee.
	FeatureSVMSolanaFeeRoundUp = "svm-solana-fee-round-up"

	// FeatureSVMSolanaCarrierBaseFee makes Solana's base fee (lamports per
	// signature, a cluster parameter on Solana too) pay for the QoreChain
	// transaction that carries it. Solana's 5,000 lamports (5 uqor) cannot pay
	// a carrier: a relayed transfer costs about 354,000 to 394,000 gas (the
	// relayer's post-quantum signature included), 35,000 to 40,000 uqor at the
	// 0.1 uqor/gas floor. Under svm-solana-fee-covers-carrier every wallet
	// therefore had to add a ComputeBudget price, which solana-cli and web3.js
	// do not do by default and which, priced per requested unit, grew without
	// bound at large unit limits.
	//
	// With the switch the base fee per signature is the price of
	// types.SolanaCarrierGasPerSignature gas at the chain's fee rate (the
	// larger of the fee market's min gas price and base fee), at least
	// Solana's 5,000 lamports: 45,000 uqor (0.045 QOR) per signature at the
	// 0.1 uqor/gas floor. getFeeForMessage reports it, so a wallet's default
	// transaction (no ComputeBudget instruction) pays its carrier. The carrier
	// rule is unchanged: a carrier whose Solana transactions do not pay its
	// fee is refused, so the relayer is never out of pocket; a transaction
	// that needs more gas than the base fee buys pays for it with Solana's
	// priority fee, and the relayer sizes the carrier's gas to what the
	// transaction paid. Needs svm-solana-compute-budget and
	// svm-solana-fee-covers-carrier.
	FeatureSVMSolanaCarrierBaseFee = "svm-solana-carrier-base-fee"

	// FeatureSVMSolanaCarrierSurcharge lets a Solana transaction pay a
	// carrier that costs more than its base fee (an account allocation, a
	// program deploy, heavy compute) without any wallet flag. At admission
	// the fee payer (its store lamports, or its window's bank balance, within
	// the window bound) puts up the difference between the carrier's fee
	// (at most its gas limit at the chain's fee rate) and what the Solana
	// fee already paid; after a successful execution the relayer returns
	// everything above ceil(min(gas limit, 5/4 x gas used + 50,000) x rate),
	// so the payer pays the carrier gas actually used (with at most a
	// quarter's margin the relayer may have planned), and a failed
	// transaction pays its carrier as a failed Solana transaction pays its
	// fee. The relayer is never out of pocket; it never decides more than the
	// bounded margin; the charge is consensus, computed from the
	// transaction's own gas. One Solana transaction per carrier with the
	// switch; carrier gas at most types.SolanaMaxCarrierGas.
	// getFeeForMessage reports it from a simulation.
	FeatureSVMSolanaCarrierSurcharge = "svm-solana-carrier-surcharge"

	// FeatureSVMAccountBinaryEncoding stores SVM accounts written from here on
	// in types.EncodeAccountBinary's compact layout instead of JSON (base64
	// data, field names): about 25% fewer bytes, and so gas, for account data.
	// Readers accept both; nothing is migrated.
	FeatureSVMAccountBinaryEncoding = "svm-account-binary-encoding"
)

// FeatureSVMRemainingComputeUnitsStaged gives Solana-ABI programs the
// sol_remaining_compute_units syscall. Solana mainnet-beta has NOT activated
// its gate (remaining_compute_units_syscall_enabled,
// 5TuppMutoyzhUSfuYdhgzD47F92GL1g89KpCZQKqedxP), and QoreChain follows
// mainnet-beta's active gates, so this switch is STAGED: in
// StagedProtocolFeatures, on on no chain. Without it a program calling the
// syscall fails, as on Solana mainnet. (The phase-2 code registered it
// unconditionally; v3.2.9 is on no network yet.) A later release moves it to
// a release list once Solana activates the gate.
const FeatureSVMRemainingComputeUnitsStaged = "svm-remaining-compute-units-staged"

// V329SVMDupFeatures are the switches of this file, enabled by the v3.2.9
// release handler.
var V329SVMDupFeatures = []string{
	FeatureSVMSolanaDuplicateAccounts,
	FeatureSVMSolanaFeeRoundUp,
	FeatureSVMSolanaCarrierBaseFee,
	FeatureSVMSolanaCarrierSurcharge,
	FeatureSVMAccountBinaryEncoding,
}
