package types

// v3.2.9, SVM phase 5 (Solana JSON-RPC parity), the parts that need consensus
// state. Below the v3.2.9 plan height both switches are off and nothing here
// writes: the chain behaves byte for byte as before. Neither opens the SVM
// lane, changes an authorisation rule or moves value; they only record what
// already happened, for the RPC to serve.
const (
	// FeatureSVMSolanaTxMeta records, for every MsgSolanaTransaction, the
	// transaction metadata Solana's getTransaction reports:
	//   - at admission (ante), the transaction record with the balances of
	//     every account key before the fee and after it, and the token
	//     balances, indexed under every account key and window key; the
	//     record stays as a failed transaction if execution fails, so
	//     getSignaturesForAddress and getTransaction find failed transactions
	//     within the record window;
	//   - after successful execution, the same record (same sequence) with
	//     the balances before this transaction (after its fee) and after it,
	//     the token balances, the inner instructions (every cross-program
	//     invocation: program, accounts, data, stack height, returned by the
	//     runtime with RuntimeFlagInnerInstructions), the return data and
	//     the fee.
	// The balances are read through the same view the RPC uses (a window key
	// as the account it acts for, a wallet's bank balance), on a free gas
	// meter: the reads cost no gas; the larger record costs its write gas.
	// Needs FeatureSVMSolanaLogsReturnData (the runtime returns the inner
	// instructions with the log).
	FeatureSVMSolanaTxMeta = "svm-solana-tx-meta"

	// FeatureSVMAccountOwnerIndex keeps an index owner -> account of the SVM
	// account store (0x60 | owner | address), written with every account
	// write and removed with every delete, and built for the existing
	// accounts by the v3.2.9 upgrade handler (and at genesis). The RPC's
	// getProgramAccounts and token-account methods read it instead of
	// scanning the whole store. The index is never read by consensus code.
	FeatureSVMAccountOwnerIndex = "svm-account-owner-index"
)

// V329SVMRPCFeatures are the switches of this file, enabled by the v3.2.9
// release handler.
var V329SVMRPCFeatures = []string{
	FeatureSVMSolanaTxMeta,
	FeatureSVMAccountOwnerIndex,
}
