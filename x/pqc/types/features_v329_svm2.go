package types

// v3.2.9, second part of the SVM work (phase 1b and phase 2). Below the v3.2.9 plan height every switch
// here is off and the chain behaves byte for byte as v3.2.8. None of them
// opens the SVM lane: it stays closed by the compile-time switch and by
// params.Enabled, which every path checks.
const (
	// FeatureSVMSolanaComputeBudget makes MsgSolanaTransaction understand the
	// ComputeBudget program as Solana does. Its instructions
	// (SetComputeUnitLimit, SetComputeUnitPrice, RequestHeapFrame,
	// SetLoadedAccountsDataSizeLimit) are validated at admission (exact
	// encoding, each kind at most once, heap frame only the default 32 KiB
	// the runtime has) and are never executed; they move nothing, so a
	// window's program scope does not apply to them. The compute unit limit
	// (requested, or 200,000 per other instruction, at most 1,400,000)
	// bounds the units all the transaction's instructions may use together,
	// and the prioritization fee, ceil(price x limit / 1,000,000) lamports,
	// is charged with the base fee from the fee payer to the relayer.
	FeatureSVMSolanaComputeBudget = "svm-solana-compute-budget"

	// FeatureSVMSolanaFeeCoversCarrier makes the relayer whole: a carrier
	// transaction holding MsgSolanaTransaction must pay its own fee in uqor
	// only, and the Solana fees of the transactions it carries (base plus
	// prioritization fee, in whole uqor) must add up to at least that fee.
	// A transaction that does not pay for its carrier is refused before
	// anything of it is admitted, so nobody can make a relayer pay more than
	// it is reimbursed. Needs FeatureSVMSolanaComputeBudget (the priority fee
	// is how a Solana client pays it).
	FeatureSVMSolanaFeeCoversCarrier = "svm-solana-fee-covers-carrier"

	// FeatureSVMSolanaProgramABI gives programs deployed from here on
	// Solana's program ABI, so a program built with the Solana toolchain runs
	// unchanged: Solana's aligned input layout (non-duplicate marker,
	// original length, 10 KiB realloc room) and Solana's syscalls
	// (sol_invoke_signed_rust and sol_invoke_signed_c with AccountInfo
	// structures, sha256/keccak over slices, sol_log_data, compute unit
	// logs). Every program deployed before keeps its legacy layout and
	// syscalls (ProgramMeta.ABIVersion); a deploy is validated against the
	// syscalls of its ABI.
	//
	// The invocation adds no authority: privileges, the program id and PDA
	// derivation come from the host frame captured before the program ran
	// (svm-cpi-host-privileges); an AccountInfo only selects which serialized
	// account it stands for and must point exactly at it; the caller's and
	// the callee's changes are judged by the frame and callee rules, and the
	// keeper's result check stays as it is. Needs the v3.2.8 frame switches
	// (svm-cpi-host-privileges, -caller-rules, -composable).
	FeatureSVMSolanaProgramABI = "svm-solana-program-abi"

	// FeatureSVMSolanaLogsReturnData returns, with each execution, one
	// ordered Solana-shaped log of the instruction (invocation framing,
	// "Program log:", "Program data:", consumed units, "Program return:"),
	// capped at Solana's 10,000 bytes, and the return data with the program
	// that set it. The SVM transaction record keeps the log, and the RPC
	// serves it and the return data (simulateTransaction, getTransaction).
	FeatureSVMSolanaLogsReturnData = "svm-solana-logs-return-data"
)

// V329SVM2Features are the switches of this file, enabled by the v3.2.9
// release handler.
var V329SVM2Features = []string{
	FeatureSVMSolanaComputeBudget,
	FeatureSVMSolanaFeeCoversCarrier,
	FeatureSVMSolanaProgramABI,
	FeatureSVMSolanaLogsReturnData,
}
