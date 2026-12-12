package types

// SVMTxRecord is a stored record of an executed SVM program transaction. It
// backs the Solana-compatible getSignaturesForAddress and getTransaction RPC
// methods. Records are kept in a bounded, recent window (see the keeper's
// tx-history window) rather than as full archival history — long-range history
// is the responsibility of the external indexer.
type SVMTxRecord struct {
	// Signature is the host chain transaction hash (uppercase hex), used as the
	// Solana-style transaction signature.
	Signature string `json:"signature"`
	// Slot is the SVM slot (chain height) at which the transaction executed.
	Slot uint64 `json:"slot"`
	// Seq is the monotonic insertion sequence (used for windowed pruning).
	Seq uint64 `json:"seq"`
	// BlockTime is the unix timestamp of the executing block.
	BlockTime int64 `json:"block_time"`
	// Sender is the base58 SVM address of the fee payer / primary signer.
	Sender string `json:"sender"`
	// ProgramID is the base58 address of the invoked program.
	ProgramID string `json:"program_id"`
	// Accounts are the base58 addresses of the instruction's input accounts.
	Accounts []string `json:"accounts"`
	// Success reports whether the execution succeeded.
	Success bool `json:"success"`
	// ComputeUnits is the compute budget consumed by the execution.
	ComputeUnits uint64 `json:"compute_units"`
	// Logs are the program log messages emitted during execution.
	Logs []string `json:"logs,omitempty"`
	// Err holds the error string when Success is false.
	Err string `json:"err,omitempty"`

	// Transaction metadata of a MsgSolanaTransaction (svm-solana-tx-meta,
	// v3.2.9). Every field is omitted when empty, so a record written
	// without the switch encodes exactly as before.
	//
	// Meta is true for a record written with the switch: the admission writes
	// it with Success false (a failed transaction stays so), execution
	// rewrites it with Success true.
	Meta bool `json:"meta,omitempty"`
	// Fee is the fee in lamports the fee payer paid (base and priority).
	Fee uint64 `json:"fee,omitempty"`
	// PreBalances and PostBalances are the lamports of every account key, in
	// the transaction's order, before and after the transaction (a failed
	// one: before and after its fee).
	PreBalances  []uint64 `json:"pre_balances,omitempty"`
	PostBalances []uint64 `json:"post_balances,omitempty"`
	// PreTokenBalances and PostTokenBalances are the SPL Token balances of
	// the account keys that are token accounts.
	PreTokenBalances  []SVMTokenBalance `json:"pre_token_balances,omitempty"`
	PostTokenBalances []SVMTokenBalance `json:"post_token_balances,omitempty"`
	// InnerInstructions are the cross-program invocations, grouped by the
	// top-level instruction that made them.
	InnerInstructions []SVMInnerInstructions `json:"inner_instructions,omitempty"`
	// ReturnData and ReturnProgram (base58) are the last instruction's
	// return data and the program that set it.
	ReturnData    []byte `json:"return_data,omitempty"`
	ReturnProgram string `json:"return_program,omitempty"`
	// IndexedAlso are further addresses the record is indexed under (the
	// accounts window signers act for), so pruning removes those entries too.
	IndexedAlso []string `json:"indexed_also,omitempty"`
}

// SVMTokenBalance is a token account's balance in a transaction record.
type SVMTokenBalance struct {
	AccountIndex uint8  `json:"account_index"`
	Mint         string `json:"mint"`
	Owner        string `json:"owner"`
	ProgramID    string `json:"program_id"`
	Amount       uint64 `json:"amount"`
	Decimals     uint8  `json:"decimals"`
}

// SVMInnerInstructions are the inner instructions of one top-level
// instruction, compiled against the transaction's account keys.
type SVMInnerInstructions struct {
	Index        uint8                         `json:"index"`
	Instructions []SVMCompiledInnerInstruction `json:"instructions"`
}

// SVMCompiledInnerInstruction is one inner instruction.
type SVMCompiledInnerInstruction struct {
	ProgramIDIndex uint8   `json:"program_id_index"`
	Accounts       []uint8 `json:"accounts"`
	Data           []byte  `json:"data"`
	StackHeight    uint32  `json:"stack_height"`
}
