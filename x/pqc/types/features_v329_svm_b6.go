package types

// v3.2.9, SVM hardening, first group. Each switch changes a consensus
// result that exists below the v3.2.9 plan height (a path v3.2.8 runs, or the
// runtime's results); every other fix of the group lives in v3.2.9-only code under
// the switches that code already has. Below the plan height every switch here
// is off and the chain behaves byte for byte as before.
const (
	// FeatureSVMTxHistoryUniqueSignature: a MsgExecuteProgram's
	// transaction record is keyed by the Cosmos transaction's hash; a second
	// MsgExecuteProgram of the same transaction overwrote the first record,
	// and pruning (which rebuilds a sequence's address index from the record
	// stored under its signature) then left the first message's index entries
	// (and later the second's) forever. With the switch the second and later
	// records of one transaction are keyed "<hash>-2", "<hash>-3", ...
	FeatureSVMTxHistoryUniqueSignature = "svm-txhistory-unique-signature"

	// FeatureSVMFailedCalleeUnits: the compute units a program
	// invoked through CPI consumed before it failed are added to its caller,
	// as on Agave (the VM's instruction meter counts them); before, a failed
	// callee's work was not reported, and a program could run its whole
	// budget in a callee that fails on purpose while paying for its own
	// units only. Successful runs are unchanged.
	FeatureSVMFailedCalleeUnits = "svm-failed-callee-units"

	// FeatureSVMV0StackGaps: an SBPF v0 program's stack is mapped
	// with Agave's gaps between frames (MemoryRegion::new_gapped, the frame
	// size as the gap), as create_vm does: a v0 program reaches Solana's call
	// depth (it faulted at about half of it) and a frame that overruns into a
	// gap faults, as on Agave. Programs of later SBPF versions are unchanged.
	FeatureSVMV0StackGaps = "svm-v0-stack-gaps"

	// FeatureSVMCryptoSyscallSurcharge: the cryptographic syscalls
	// keep Agave's compute unit costs (programs budget with them), and the
	// gas the transaction pays for them is raised to what they cost the
	// validators: the runtime reports the extra units of each costly call
	// (alt_bn128, poseidon, curve25519, BLS12-381, secp256k1) and the
	// keeper charges them at the compute gas rate. The compute budget,
	// compute unit limits and what a program sees are unchanged. Factors
	// calibrated on the validator machine class (c6i), x/svm runtime
	// v329_sysvar_crypto.rs surcharge. Rides on svm-crypto-syscalls.
	FeatureSVMCryptoSyscallSurcharge = "svm-crypto-syscall-surcharge"

	// FeatureSVMDeploySBPFVersions: a program deployed from here
	// on must be an SBPF version mainnet-beta deploys (v0 to v3), and its
	// ELF is checked with reject_broken_elfs, as Agave's deployment does:
	// v1, v2 and v3 are active on mainnet-beta (SIMD-0166, -0173/0174,
	// -0178/0189/0377), v4 is not; a program calling a syscall the chain
	// does not offer is refused at deploy (before, it deployed and failed
	// when called). Programs already deployed keep running.
	FeatureSVMDeploySBPFVersions = "svm-deploy-sbpf-versions"

	// FeatureSVMInstructionTraceCap (I-3): a Solana transaction's instruction
	// trace (its top-level instructions and every invocation they make) is
	// at most 64 entries, Agave's MAX_INSTRUCTION_TRACE_LENGTH; the
	// invocation that would exceed it fails. Rides on svm-sysvar-syscalls and
	// svm-solana-program-abi (the room travels after the sysvar extension).
	FeatureSVMInstructionTraceCap = "svm-instruction-trace-cap"

	// FeatureSVMSiblingEpochStakeSyscalls (I-2): the syscalls
	// sol_get_processed_sibling_instruction and sol_get_epoch_stake are
	// registered, with Agave's semantics and costs, so Solana programs that
	// import them load and run. The chain has no Solana vote accounts: a
	// vote account's stake is 0; the total is the chain's bonded stake in
	// lamports (the bonded pool). Rides on svm-sysvar-syscalls and
	// svm-solana-program-abi.
	FeatureSVMSiblingEpochStakeSyscalls = "svm-sibling-epoch-stake-syscalls"
)

// V329SVMR6Features are the switches of this file, enabled by the v3.2.9
// release handler.
var V329SVMR6Features = []string{
	FeatureSVMTxHistoryUniqueSignature,
	FeatureSVMFailedCalleeUnits,
	FeatureSVMV0StackGaps,
	FeatureSVMCryptoSyscallSurcharge,
	FeatureSVMDeploySBPFVersions,
	FeatureSVMInstructionTraceCap,
	FeatureSVMSiblingEpochStakeSyscalls,
}
