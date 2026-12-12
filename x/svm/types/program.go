package types

// ProgramMeta stores metadata about a deployed SVM program.
type ProgramMeta struct {
	ProgramAddress   [32]byte `json:"program_address"`
	UpgradeAuthority [32]byte `json:"upgrade_authority"` // zero = immutable
	DeploySlot       uint64   `json:"deploy_slot"`
	LastDeploySlot   uint64   `json:"last_deploy_slot"`
	DataAccount      [32]byte `json:"data_account"` // where BPF bytecode is stored
	// ABIVersion is the program's input layout and syscall ABI
	// (ProgramABILegacy or ProgramABISolana, v3.2.9). Omitted when legacy, so
	// every program stored before v3.2.9 encodes exactly as it did.
	ABIVersion uint8 `json:"abi_version,omitempty"`
	// VisibleFromSlot is the first slot in which code the upgradeable loader
	// installed (Deploy, Upgrade, Extend) can be invoked: the slot after, as
	// Agave's delayed visibility (v3.2.9, svm-upgradeable-loader). Zero (and
	// omitted, so earlier records encode as before) for code installed by
	// MsgDeployProgram, which keeps its immediate visibility.
	VisibleFromSlot uint64 `json:"visible_from_slot,omitempty"`
	// CodeHash is the SHA-256 of the program's runnable code, recorded from
	// crossvm-bridge-svm (v3.2.10) for the EVM bridge's code pins: at a
	// MsgDeployProgram, and otherwise the first time a pin needs it.
	// CodeHashFrom is VisibleFromSlot when it was recorded: every loader
	// operation that changes the code (deploy, upgrade, extend) moves
	// VisibleFromSlot to a later slot, so a hash whose CodeHashFrom differs
	// is stale and is computed again. Omitted when unset, so every program
	// stored before v3.2.10 encodes as before.
	CodeHash     []byte `json:"code_hash,omitempty"`
	CodeHashFrom uint64 `json:"code_hash_from,omitempty"`
}

// CachedCodeHash returns the recorded code hash, if it is current.
func (m ProgramMeta) CachedCodeHash() ([32]byte, bool) {
	var h [32]byte
	if len(m.CodeHash) != 32 || m.CodeHashFrom != m.VisibleFromSlot {
		return h, false
	}
	copy(h[:], m.CodeHash)
	return h, true
}

// ExecutionResult holds the outcome of an SVM program execution.
type ExecutionResult struct {
	Success          bool         `json:"success"`
	ReturnData       []byte       `json:"return_data"`
	ComputeUnitsUsed uint64       `json:"compute_units_used"`
	Logs             []string     `json:"logs"`
	ModifiedAccounts []SVMAccount `json:"modified_accounts"`
	Error            string       `json:"error,omitempty"`
	// SurchargeUnits are the extra units of the crypto syscall surcharge
	// (RuntimeFlagCryptoSurcharge): charged as gas only.
	// TraceInvocations are the invocations the instruction made
	// (RuntimeFlagTraceCap). Not part of any encoded output.
	SurchargeUnits   uint64 `json:"-"`
	TraceInvocations uint32 `json:"-"`
	// PDASigners are the program derived addresses the top-level program
	// signed for with sol_invoke_signed during this execution, as the runtime
	// derived them from the program id it holds (svm-cpi-host-privileges).
	// Empty without that switch. Not part of any encoded output.
	PDASigners [][32]byte `json:"-"`
	// Attested is true when the runtime reported the attestation of
	// svm-cpi-composable: InvokedPrograms (every program that ran, the
	// top-level one first) and PDAPairs ({program, pda} for every PDA a program
	// signed for), both from host memory. Not part of any encoded output.
	Attested        bool          `json:"-"`
	InvokedPrograms [][32]byte    `json:"-"`
	PDAPairs        [][2][32]byte `json:"-"`
	// SeedSigned are accounts a System *WithSeed instruction run through an
	// invocation derived from a base that signed in the calling frame
	// (svm-system-with-seed-cpi). Not part of any encoded output.
	SeedSigned [][32]byte `json:"-"`
	// SeedBases holds, with RuntimeFlagSeedBases, the base each SeedSigned
	// account was derived from (same order and length). Not encoded.
	SeedBases [][32]byte `json:"-"`
	// LoaderCalls are the upgradeable loader invocations the program made
	// (RuntimeFlagLoaderCPI), in order, with the privileges the runtime
	// resolved from the caller's frame. Not encoded.
	LoaderCalls []LoaderCall `json:"-"`
	// ReturnProgram is the program that set ReturnData, with
	// RuntimeFlagLogsReturnData (v3.2.9). Not encoded.
	ReturnProgram [32]byte `json:"-"`
	// InnerInstructions are the cross-program invocations of this
	// execution, in order, with RuntimeFlagInnerInstructions (v3.2.9);
	// InnerTruncated says the runtime's bound dropped some. Not encoded.
	InnerInstructions []InnerInstruction `json:"-"`
	InnerTruncated    bool               `json:"-"`
}

// InnerInstruction is one cross-program invocation as the runtime reported
// it (svm-solana-tx-meta).
type InnerInstruction struct {
	ProgramID   [32]byte
	Accounts    []InnerAccount
	Data        []byte
	StackHeight uint32
}

// InnerAccount is an account of an inner instruction with the privileges the
// invocation asked for.
type InnerAccount struct {
	Key      [32]byte
	Signer   bool
	Writable bool
}

// LoaderCall is one invocation of the upgradeable loader by a program
// (v3.2.9, svm-upgradeable-loader): its instruction data and accounts, each
// with the signer and writable privileges the runtime resolved from the
// caller's frame (a signer is a transaction signer passed down or a PDA the
// caller signed for with its own seeds).
type LoaderCall struct {
	Data     []byte
	Accounts []AccountMeta
}
