package types

// v3.2.9, SVM phase 4b: address lookup
// tables, v0 lookup resolution, Solana's writable demotion rules and heap
// frames. Below the v3.2.9 plan height every switch here is off and the chain
// behaves byte for byte as before. None of them opens the SVM lane.
const (
	// FeatureSVMAddressLookupTables adds the Address Lookup Table program
	// (AddressLookupTab1e1111111111111111111111111) as a built-in of the
	// runtime (runtime flag bit 47), reachable at the top level and through
	// a cross-program invocation as on Solana: CreateLookupTable,
	// FreezeLookupTable, ExtendLookupTable, DeactivateLookupTable and
	// CloseLookupTable with Solana's account layout, derivation and
	// activation/deactivation slot rules. Every instruction needs the
	// table's authority as a signer (a transaction signer, or a PDA its
	// program signs for with invoke_signed; create needs it too), every
	// lamport moved comes from a signing payer, and the result goes through
	// the same v3.2.8 result checks (attested ones through a CPI) and
	// settlement as any other instruction.
	FeatureSVMAddressLookupTables = "svm-address-lookup-tables"

	// FeatureSVMSolanaV0Lookups resolves the address table lookups of a v0
	// message in MsgSolanaTransaction (before it they were refused). A table
	// must exist, be owned by the lookup table program, be active, and every
	// index must be below its active length (addresses added in the current
	// slot are not usable yet). A loaded address is never a signer; a loaded
	// address that repeats a static key (before or after a window key is
	// replaced by its account) or another loaded address is refused, so a
	// lookup can never give an address the verified-signer status of a key
	// the message names. Needs FeatureSVMAddressLookupTables.
	FeatureSVMSolanaV0Lookups = "svm-solana-v0-lookups"

	// FeatureSVMSolanaWritableDemotion applies Solana's demotion rules to
	// every key of a Solana transaction: a reserved account key (built-in
	// programs and sysvars) is never writable, and an invoked program id is
	// demoted to read-only unless the upgradeable BPF loader is one of the
	// transaction's keys. Before it only invoked program ids were demoted,
	// always. Writability never confers authority; all v3.2.8 rules still
	// apply to the keeper's result.
	FeatureSVMSolanaWritableDemotion = "svm-solana-writable-demotion"

	// FeatureSVMSolanaHeapFrame lets a Solana transaction's ComputeBudget
	// RequestHeapFrame ask for any heap between 32 KiB and 256 KiB in whole
	// KiB, as Solana does (before it only 32 KiB was accepted). Every BPF
	// program the transaction runs, cross-program callees included, gets that
	// heap and pays Solana's heap cost (8 units per 32 KiB page above the
	// first) in its own frame before it runs. Needs
	// FeatureSVMSolanaComputeBudget and a runtime that knows the heap field.
	FeatureSVMSolanaHeapFrame = "svm-solana-heap-frame"
)

// V329SVMALTFeatures are the switches of this file, enabled by the v3.2.9
// release handler.
var V329SVMALTFeatures = []string{
	FeatureSVMAddressLookupTables,
	FeatureSVMSolanaV0Lookups,
	FeatureSVMSolanaWritableDemotion,
	FeatureSVMSolanaHeapFrame,
}
