package types

import (
	"encoding/binary"
	"errors"
)

// SVMExecutor abstracts the BPF execution engine (Rust FFI in full, stub in public).
type SVMExecutor interface {
	// Execute runs a BPF program with the given instruction and accounts.
	Execute(program []byte, instruction []byte, accounts []SVMAccount,
		computeBudget uint64) (*ExecutionResult, error)

	// ExecuteV2 runs a BPF program with full Solana-compatible account context.
	// Accounts are serialized into the BPF input format and modified accounts
	// are deserialized from the result buffer after execution.
	ExecuteV2(program []byte, accounts []SVMAccount, metas []AccountMeta,
		instructionData []byte, programID [32]byte,
		computeBudget uint64, blockTime int64) (*ExecutionResult, error)

	// ExecuteV2WithPrograms runs a BPF program like ExecuteV2 but also supplies a
	// registry of other deployed programs (keyed by 32-byte program ID), enabling
	// BPF->BPF cross-program invocation from the Solana-compatible execution path.
	ExecuteV2WithPrograms(program []byte, accounts []SVMAccount, metas []AccountMeta,
		instructionData []byte, programID [32]byte, programs map[[32]byte][]byte,
		computeBudget uint64, blockTime int64) (*ExecutionResult, error)

	// ExecuteNative runs a native program directly (no BPF interpretation).
	// The program is identified by its 32-byte ID and must be registered in
	// the runtime's native program table.
	ExecuteNative(programID [32]byte, accounts []SVMAccount, metas []AccountMeta,
		instructionData []byte, blockTime int64) (*ExecutionResult, error)

	// ValidateProgram verifies a BPF ELF binary is well-formed.
	ValidateProgram(bytecode []byte) error

	// Close releases executor resources.
	Close()
}

// MeteredExecutor is implemented by a runtime that can charge syscalls by the
// bytes they touch (v3.2.5, svm-compute-gas). Once that feature is active the
// keeper runs BPF programs only through it: without byte metering the compute
// unit count does not bound the work a program does, so charging gas per unit
// would not bound it either.
type MeteredExecutor interface {
	ExecuteV2Metered(program []byte, accounts []SVMAccount, metas []AccountMeta,
		instructionData []byte, programID [32]byte, programs map[[32]byte][]byte,
		computeBudget uint64, blockTime int64) (*ExecutionResult, error)
}

// Runtime flags of the v3 entry (v3.2.8). Each mirrors a FLAG_* constant of
// the Rust runtime and is set from the protocol feature named beside it.
const (
	RuntimeFlagByteMetering         uint64 = 1 << 0  // svm-compute-gas (v3.2.5)
	RuntimeFlagFullResult           uint64 = 1 << 1  // svm-result-full-fields
	RuntimeFlagTokenOwnerCheck      uint64 = 1 << 2  // svm-token-owner-checks
	RuntimeFlagCPIDepthBounded      uint64 = 1 << 3  // svm-cpi-depth-bounded
	RuntimeFlagMemcpyNoOverlap      uint64 = 1 << 4  // svm-memcpy-no-overlap
	RuntimeFlagPDASeedLimits        uint64 = 1 << 5  // svm-pda-seed-limits
	RuntimeFlagConsensusSysvars     uint64 = 1 << 6  // svm-consensus-sysvars
	RuntimeFlagNonzeroReturn        uint64 = 1 << 7  // svm-nonzero-return-fails
	RuntimeFlagHostPrivileges       uint64 = 1 << 8  // svm-cpi-host-privileges
	RuntimeFlagTokenSPL             uint64 = 1 << 9  // svm-token-spl-semantics
	RuntimeFlagMetadataNotNat       uint64 = 1 << 10 // svm-metadata-not-native
	RuntimeFlagATAIdempotent        uint64 = 1 << 11 // svm-ata-idempotent-verified
	RuntimeFlagCPICalleeRules       uint64 = 1 << 12 // svm-cpi-callee-rules
	RuntimeFlagATAPrefunded         uint64 = 1 << 13 // svm-ata-prefunded-create
	RuntimeFlagTokenCloseFrozen     uint64 = 1 << 14 // svm-token-close-frozen-refused
	RuntimeFlagCPICallerRules       uint64 = 1 << 15 // svm-cpi-caller-rules
	RuntimeFlagCPIComposable        uint64 = 1 << 16 // svm-cpi-composable
	RuntimeFlagSystemSeedBase       uint64 = 1 << 17 // svm-system-with-seed
	RuntimeFlagPDASigningMeter      uint64 = 1 << 18 // svm-pda-signing-metered
	RuntimeFlagReentrancyGuard      uint64 = 1 << 19 // svm-cpi-reentrancy-guard
	RuntimeFlagATAPayerSystem       uint64 = 1 << 20 // svm-ata-payer-system
	RuntimeFlagResultSizeExact      uint64 = 1 << 21 // svm-result-size-exact
	RuntimeFlagSystemSeedCPI        uint64 = 1 << 22 // svm-system-with-seed-cpi
	RuntimeFlagNestedAttrib         uint64 = 1 << 23 // svm-cpi-nested-attribution
	RuntimeFlagResultBounded        uint64 = 1 << 24 // svm-result-buffer-bounded
	RuntimeFlagSeedBases            uint64 = 1 << 25 // svm-relayed-seed-lock-canonical-base
	RuntimeFlagRegistrySharedCharge uint64 = 1 << 26 // svm-cpi-registry-shared-charge
	RuntimeFlagSystemOwnerChecks    uint64 = 1 << 27 // svm-system-owner-checks
	RuntimeFlagSolanaABI            uint64 = 1 << 28 // svm-solana-program-abi (v3.2.9)
	RuntimeFlagLogsReturnData       uint64 = 1 << 29 // svm-solana-logs-return-data (v3.2.9)
	RuntimeFlagSysvarSyscalls       uint64 = 1 << 40 // svm-sysvar-syscalls (v3.2.9 phase 4a)
	RuntimeFlagCryptoSyscalls       uint64 = 1 << 41 // svm-crypto-syscalls (v3.2.9 phase 4a)
	RuntimeFlagCryptoStaged         uint64 = 1 << 42 // svm-crypto-syscalls-staged (blake3, big_mod_exp)
	// RuntimeFlagDuplicateAccounts is svm-solana-duplicate-accounts (v3.2.9).
	// Bit 44: bits 40/41 (sysvar syscalls) and 48..56 (heap frame field)
	// belong to other v3.2.9 phases.
	RuntimeFlagDuplicateAccounts uint64 = 1 << 44
	// RuntimeFlagRemainingCUStaged is svm-remaining-compute-units-staged
	// (v3.2.9, staged on every chain).
	RuntimeFlagRemainingCUStaged uint64 = 1 << 43
	// RuntimeFlagLoaderCPI (svm-upgradeable-loader, v3.2.9): a Solana-ABI
	// program's invocation of the upgradeable loader is checked against the
	// caller's frame and returned in ExecutionResult.LoaderCalls; the keeper
	// runs it after the instruction.
	RuntimeFlagLoaderCPI uint64 = 1 << 45
	// RuntimeFlagInnerInstructions returns every cross-program invocation
	// with the result (svm-solana-tx-meta, v3.2.9). Needs
	// RuntimeFlagLogsReturnData. Bit 46.
	RuntimeFlagInnerInstructions uint64 = 1 << 46

	// v3.2.9 (features_v329_svm_b6.go), bits 30..34:
	// RuntimeFlagFailedCalleeUnits: a failed BPF callee's units count
	// (svm-failed-callee-units).
	RuntimeFlagFailedCalleeUnits uint64 = 1 << 30
	// RuntimeFlagV0StackGaps: SBPF v0 stacks are mapped gapped as on Agave
	// (svm-v0-stack-gaps).
	RuntimeFlagV0StackGaps uint64 = 1 << 31
	// RuntimeFlagCryptoSurcharge: the costly crypto syscalls report extra
	// units (ExecutionResult.SurchargeUnits) the keeper charges as gas
	// (svm-crypto-syscall-surcharge). Needs RuntimeFlagCryptoSyscalls.
	RuntimeFlagCryptoSurcharge uint64 = 1 << 32
	// RuntimeFlagTraceCap: the transaction's instruction trace is bounded
	// (svm-instruction-trace-cap); the room travels in RuntimeSysvars.Trailer
	// and ExecutionResult.TraceInvocations reports the invocations made.
	RuntimeFlagTraceCap uint64 = 1 << 33
	// RuntimeFlagSiblingEpochStake: sol_get_processed_sibling_instruction and
	// sol_get_epoch_stake (svm-sibling-epoch-stake-syscalls); the earlier
	// top-level instructions and the stake travel in RuntimeSysvars.Trailer.
	RuntimeFlagSiblingEpochStake uint64 = 1 << 34

	// v3.2.9 (features_v329_svm_b7.go), bit 35:
	// RuntimeFlagPDASearchPerAttempt: sol_try_find_program_address charges
	// each bump attempt before it runs and tries bumps 255..1, as Agave does
	// (svm-pda-search-per-attempt).
	RuntimeFlagPDASearchPerAttempt uint64 = 1 << 35

	// v3.2.9 (features_v329_svm_b8.go), bit 36:
	// RuntimeFlagWorkSurcharge: memory copies, hash slices, CPI caller input
	// and the first load of a callee are surcharged by their work, as gas
	// only, through the crypto surcharge's slack (svm-runtime-work-surcharge).
	// Also every CPI account meta. Needs
	// RuntimeFlagCryptoSurcharge.
	RuntimeFlagWorkSurcharge uint64 = 1 << 36
)

// RuntimeSysvars are the consensus values of the Clock and Rent sysvars handed
// to the runtime with RuntimeFlagConsensusSysvars. ExemptionThresholdBits is the
// IEEE 754 encoding of the rent exemption threshold, computed by the keeper from
// the decimal param with a correctly rounded parse, so every node passes the
// same bits.
type RuntimeSysvars struct {
	Slot                   uint64
	Epoch                  uint64
	LeaderScheduleEpoch    uint64
	EpochStartTimestamp    int64
	LamportsPerByteYear    uint64
	ExemptionThresholdBits uint64
	BurnPercent            uint8
	// Ext is the sysvar extension appended to the buffer with
	// RuntimeFlagSysvarSyscalls (SysvarValues.RuntimeExt); nil otherwise.
	Ext []byte
	// Trailer follows Ext with RuntimeFlagTraceCap or
	// RuntimeFlagSiblingEpochStake (v3.2.9): epoch stake u64 | trace
	// room u16 | n u16 | the n top-level instructions of the transaction up to
	// and including the running one (program 32 | nacc u16 | nacc x (key 32 |
	// signer u8 | writable u8) | dlen u16 | data). EncodeRuntimeTrailer.
	Trailer []byte
	// SurchargeSlack is passed with RuntimeFlagCryptoSurcharge (v3.2.9) as the last 8 bytes of the buffer (u64 LE, after the
	// extension and the trailer): the compute units the transaction's gas
	// pays beyond the run's compute budget (math.MaxUint64 with no gas
	// limit). The surcharge may use this slack; beyond it the runtime takes
	// the surcharge from the compute meter as it is incurred, so the units
	// used plus the surcharge never exceed what the gas pays.
	SurchargeSlack uint64
}

// EncodeRuntimeTrailer is RuntimeSysvars.Trailer. ixs are the transaction's
// top-level instructions up to and including the running one (at least one,
// at most 64).
func EncodeRuntimeTrailer(epochStake uint64, room uint16, ixs []SolanaInstruction) []byte {
	b := binary.LittleEndian.AppendUint64(nil, epochStake)
	b = binary.LittleEndian.AppendUint16(b, room)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(ixs)))
	for _, ix := range ixs {
		b = append(b, ix.ProgramID[:]...)
		b = binary.LittleEndian.AppendUint16(b, uint16(len(ix.Accounts)))
		for _, a := range ix.Accounts {
			b = append(b, a.Address[:]...)
			s, w := byte(0), byte(0)
			if a.IsSigner {
				s = 1
			}
			if a.IsWritable {
				w = 1
			}
			b = append(b, s, w)
		}
		b = binary.LittleEndian.AppendUint16(b, uint16(len(ix.Data)))
		b = append(b, ix.Data...)
	}
	return b
}

// RuntimeOptions are the arguments of the v3 entry beyond the v2 ones.
type RuntimeOptions struct {
	Flags   uint64
	Sysvars RuntimeSysvars
}

// SolanaABIMagic marks Solana's program ABI (v3.2.9, svm-solana-program-abi).
// A deploy whose bytecode starts with it asks for Solana's ABI (the marker is
// stripped, ProgramMeta.ABIVersion records the ABI), and the keeper puts it in
// front of such a program's bytecode when it hands it to the runtime, in the
// entry and in the invocation registry. An ELF starts with 0x7F 'E' 'L' 'F',
// so the marker is never the start of a program.
var SolanaABIMagic = []byte("QSVMABI1")

// Program ABI versions (ProgramMeta.ABIVersion).
const (
	// ProgramABILegacy is the QoreChain input layout and syscalls of every
	// program deployed before v3.2.9.
	ProgramABILegacy uint8 = 0
	// ProgramABISolana is Solana's aligned input layout and syscall ABI.
	ProgramABISolana uint8 = 1
)

// ABIProgramValidator validates a program being deployed against the
// syscalls of its ABI (v3.2.9).
type ABIProgramValidator interface {
	ValidateProgramABI(bytecode []byte, abi uint8) error
}

// DeployProgramValidator verifies a program as Agave's deployment does
// (svm-deploy-sbpf-versions): SBPF v0..v3 only and
// reject_broken_elfs, against the syscalls the v3 flags switch on.
type DeployProgramValidator interface {
	ValidateProgramDeploy(bytecode []byte, abi uint8, flags uint64) error
}

// ExecutionLogsError is a failed execution's error together with the log the
// runtime returned for it (v3.2.9, svm-solana-logs-return-data), so a
// simulation can show why a program failed. Its text is the error's own: it
// never changes what failed or how the failure reads.
type ExecutionLogsError struct {
	Err  error
	Logs []string
	// Inner are the failed run's cross-program invocations up to the
	// failure (RuntimeFlagInnerInstructions), for simulations.
	Inner []InnerInstruction
}

func (e *ExecutionLogsError) Error() string { return e.Err.Error() }
func (e *ExecutionLogsError) Unwrap() error { return e.Err }

// ExecutionSurchargeError is a failed run's error carrying the crypto
// surcharge units it reported (RuntimeFlagCryptoSurcharge): the keeper charges them on the failure path too. Its text is
// the wrapped error's.
type ExecutionSurchargeError struct {
	Err   error
	Units uint64
}

func (e *ExecutionSurchargeError) Error() string { return e.Err.Error() }
func (e *ExecutionSurchargeError) Unwrap() error { return e.Err }

// FailedRunSurcharge is the surcharge units a failed run's error carries (0
// when none).
func FailedRunSurcharge(err error) uint64 {
	var s *ExecutionSurchargeError
	if errors.As(err, &s) {
		return s.Units
	}
	return 0
}

// HardenedExecutor is implemented by a runtime that has the v3 entry
// (v3.2.8). Once any v3.2.8 runtime switch is active the keeper runs native
// and user programs only through it; a runtime without it is refused rather
// than run without the switches the chain asked for.
type HardenedExecutor interface {
	ExecuteV3(program []byte, accounts []SVMAccount, metas []AccountMeta,
		instructionData []byte, programID [32]byte, programs map[[32]byte][]byte,
		computeBudget uint64, blockTime int64, opts RuntimeOptions) (*ExecutionResult, error)
}
