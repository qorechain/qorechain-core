package types

import errorsmod "cosmossdk.io/errors"

var (
	ErrProgramNotFound       = errorsmod.Register(ModuleName, 2, "program not found")
	ErrAccountNotFound       = errorsmod.Register(ModuleName, 3, "SVM account not found")
	ErrInvalidBytecode       = errorsmod.Register(ModuleName, 4, "invalid BPF bytecode")
	ErrComputeBudgetExceeded = errorsmod.Register(ModuleName, 5, "compute budget exceeded")
	ErrInsufficientLamports  = errorsmod.Register(ModuleName, 6, "insufficient lamports")
	ErrRentNotExempt         = errorsmod.Register(ModuleName, 7, "account not rent-exempt")
	ErrAccountAlreadyExists  = errorsmod.Register(ModuleName, 8, "SVM account already exists")
	ErrInvalidAccountOwner   = errorsmod.Register(ModuleName, 9, "invalid account owner")
	ErrMaxCPIDepthExceeded   = errorsmod.Register(ModuleName, 10, "max CPI depth exceeded")
	ErrSVMDisabled           = errorsmod.Register(ModuleName, 11, "SVM module is disabled")
	ErrInvalidAddress        = errorsmod.Register(ModuleName, 12, "invalid SVM address")
	ErrProgramNotExecutable  = errorsmod.Register(ModuleName, 13, "program account is not executable")
	ErrInvalidSignature      = errorsmod.Register(ModuleName, 14, "invalid signature")
	ErrInvalidInstruction    = errorsmod.Register(ModuleName, 15, "invalid instruction data")
	ErrCPINotSupported       = errorsmod.Register(ModuleName, 16, "CPI to non-native programs not supported")
	ErrInvalidTokenAccount   = errorsmod.Register(ModuleName, 17, "invalid token account data")
	ErrInvalidMint           = errorsmod.Register(ModuleName, 18, "invalid mint data")
	ErrAirdropExceeded       = errorsmod.Register(ModuleName, 19, "airdrop rate limit exceeded")
	ErrBlockhashExpired      = errorsmod.Register(ModuleName, 20, "blockhash expired")
	ErrNativeProgramError    = errorsmod.Register(ModuleName, 21, "native program execution error")
	// ErrUnauthorized guards value movement out of an account that did not
	// authorise it. Declaring an account WRITABLE is not authorisation; only a
	// verified signature is. See the settlement pass in the executor.
	ErrUnauthorized = errorsmod.Register(ModuleName, 22, "unauthorized account modification")
	// ErrCustodyCapExceeded refuses a transfer that would lift the svm module
	// account above max_custody_uqor (svm-lane-governed only).
	ErrCustodyCapExceeded = errorsmod.Register(ModuleName, 23, "svm custody cap exceeded")
	// ErrSimulationBusy answers a simulation that found every simulation slot
	// taken (svm-simulation-bounded). Simulations only; never in a block.
	ErrSimulationBusy = errorsmod.Register(ModuleName, 24, "svm simulation slots busy, retry later")
)

// v3.2.9 Solana wire-format transactions. Codes start at 40 so other v3.2.9
// work registering the next free codes cannot collide.
var (
	ErrInvalidSolanaTx        = errorsmod.Register(ModuleName, 40, "invalid solana transaction")
	ErrSolanaTxReplay         = errorsmod.Register(ModuleName, 41, "solana transaction already processed")
	ErrSolanaTxNotEnabled     = errorsmod.Register(ModuleName, 42, "solana wire-format transactions are not enabled")
	ErrSolanaSignerNotAllowed = errorsmod.Register(ModuleName, 43, "solana signer may not act for this account")
	ErrSolanaTxFailed         = errorsmod.Register(ModuleName, 44, "solana transaction failed")
)

// v3.2.9 incident-variant fixes. Codes start at 80 so the other v3.2.9 SVM
// branches (loader, address lookup tables) registering the next free codes
// cannot collide.
var (
	// ErrSVMLaneTripped refuses an SVM execution, deploy or account creation
	// while the circuit breaker has tripped the SVM lane
	// (svm-lane-circuit-breaker).
	ErrSVMLaneTripped = errorsmod.Register(ModuleName, 80, "svm lane closed by the circuit breaker")
)

// v3.2.9 BPF Upgradeable Loader (svm-upgradeable-loader). Codes 70-79 (60-61
// are the address lookup tables, 80 the lane circuit breaker).
var (
	// ErrLoaderInstruction is a loader instruction refused for its data,
	// accounts or account states (Solana's InvalidArgument,
	// InvalidAccountData, AccountAlreadyInitialized and the like).
	ErrLoaderInstruction = errorsmod.Register(ModuleName, 70, "upgradeable loader instruction failed")
	// ErrLoaderAuthority is a loader instruction refused because the recorded
	// authority did not sign, does not match, or the program is immutable.
	ErrLoaderAuthority = errorsmod.Register(ModuleName, 71, "upgradeable loader authority check failed")
)
