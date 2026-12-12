package types

// v3.2.9, SVM phase 3: Solana's
// BPF Upgradeable Loader v3. Below the v3.2.9 plan height the switch is off
// and the chain behaves byte for byte as v3.2.8: an instruction to the loader
// id fails as "program not found", MsgDeployProgram writes the v3.2.8 layout
// and program bytecode is read as v3.2.8 reads it. It does not open the SVM
// lane: that stays closed by the compile-time switch and params.Enabled.
const (
	// FeatureSVMUpgradeableLoader runs the loader
	// (BPFLoaderUpgradeab1e11111111111111111111111) as a native program of the
	// keeper, reachable only as an instruction of a MsgSolanaTransaction (never
	// through MsgExecuteProgram, the cross-VM call or a CPI from a program):
	// InitializeBuffer, Write, DeployWithMaxDataLen, Upgrade, SetAuthority,
	// SetAuthorityChecked, Close and ExtendProgramChecked, with Solana's
	// account layouts (Buffer, Program, ProgramData at the PDA of the program
	// id) and Solana's checks, plus three stricter rules: InitializeBuffer and
	// the close of an uninitialized account need that account's own
	// signature, a deploy needs the program account's signature, and the
	// unchecked ExtendProgram is refused (as on Solana since
	// enable_extend_program_checked). Authority is a signature only: the
	// recorded authority must be a verified signer of the Solana transaction.
	// Buffer, Program and ProgramData accounts are owned by the loader, never
	// by the program (IR-2), so no program instruction can make them writable
	// (svm-bytecode-loader-owned). Code installed by the loader runs with
	// Solana's program ABI (svm-solana-program-abi). From the switch on,
	// MsgDeployProgram also writes the loader layout (upgrade authority the
	// deployer), and the v3.2.9 release handler moves every program deployed
	// before into it (ProgramData at the PDA, the old bytecode account
	// removed, lamports carried over, authority the deployer).
	// Needs svm-solana-wire-tx, svm-solana-program-abi and
	// svm-bytecode-loader-owned; refuses to run without them.
	FeatureSVMUpgradeableLoader = "svm-upgradeable-loader"
)

// V329SVMLoaderFeatures are the switches of this file, enabled by the v3.2.9
// release handler.
var V329SVMLoaderFeatures = []string{
	FeatureSVMUpgradeableLoader,
}
