package types

// v3.2.9 phase 4a of the SVM work: Solana's sysvar accounts and syscalls, and the crypto syscalls.
// Below the v3.2.9 plan height every switch here is off and the chain behaves
// byte for byte as v3.2.8: no sysvar account is served, no new state is
// written, and the runtime runs with the v3.2.8 syscall loaders (a program
// that names one of the new syscalls fails as before, unresolved). None of
// them opens the SVM lane: it stays closed by the compile-time switch and by
// params.Enabled, which every path checks.
const (
	// FeatureSVMSysvarAccounts serves the Clock, Rent, EpochSchedule,
	// SlotHashes, EpochRewards, LastRestartSlot, Fees and Instructions
	// sysvar accounts to any instruction that
	// lists them, in Solana's serialization and owned by the Sysvar program:
	// Clock slot = block height, epoch = slot / 432,000, leader schedule
	// epoch = epoch + 1, unix timestamp = the block header time, epoch start
	// timestamp = the header time of the first block of the epoch that ran
	// with this switch (recorded in BeginBlock); Rent from the x/svm rent
	// params (the same values as the keeper's rent-exempt minimum), burn 0;
	// EpochSchedule fixed: 432,000 slots, offset 432,000, no warmup;
	// SlotHashes: (slot, block hash) for each of the up to 512 previous
	// slots, newest first, in Solana's 20,488-byte account (block hashes are
	// kept for 512 heights while a sysvar switch is on); EpochRewards: no distribution in progress (all zero, active
	// false); LastRestartSlot: 0 (no Solana-style cluster restart); Fees:
	// 5000 lamports per signature (the MsgSolanaTransaction fee);
	// Instructions: every instruction of the transaction (one for
	// MsgExecuteProgram) and the index of the running one. A sysvar listed
	// as writable is demoted to read-only, as Solana demotes it, so no
	// instruction can change one; the stored record at a sysvar address, if
	// any, is never read or written.
	FeatureSVMSysvarAccounts = "svm-sysvar-accounts"

	// FeatureSVMSysvarSyscalls adds sol_get_sysvar (Clock, Rent,
	// EpochSchedule, SlotHashes, EpochRewards, LastRestartSlot),
	// sol_get_epoch_schedule_sysvar, sol_get_epoch_rewards_sysvar and
	// sol_get_last_restart_slot (sol_get_fees_sysvar stays absent, as
	// disable_fees_sysvar is active on mainnet-beta), and runs
	// sol_get_clock_sysvar and sol_get_rent_sysvar as agave 4.0.3 does
	// (compute units 100 + the size of the value, 8-byte alignment, the full
	// in-memory layout written). The values are the ones the sysvar accounts
	// carry. A getter never writes into the input region
	// (syscall_parameter_address_restrictions, active on mainnet-beta).
	// Needs svm-consensus-sysvars (v3.2.8).
	FeatureSVMSysvarSyscalls = "svm-sysvar-syscalls"

	// FeatureSVMCryptoSyscalls adds the crypto syscalls Solana mainnet-beta
	// has active: sol_secp256k1_recover, sol_curve_validate_point,
	// sol_curve_group_op, sol_curve_multiscalar_mul (curve25519 Edwards and
	// Ristretto), sol_curve_decompress and sol_curve_pairing_map with
	// BLS12-381 in the curve syscalls (SIMD-0388), sol_alt_bn128_group_op
	// (G1 and G2, both endiannesses), sol_alt_bn128_compression and
	// sol_poseidon (padding enforced). Each is a copy of agave-syscalls
	// 4.0.3 with its compute units, on the crates agave uses
	// (solana-curve25519, agave-bls12-381, solana-bn254, solana-poseidon,
	// libsecp256k1). No floats, no host state: the results depend only on
	// the inputs.
	FeatureSVMCryptoSyscalls = "svm-crypto-syscalls"

	// FeatureSVMCryptoSyscallsStaged adds sol_blake3 and sol_big_mod_exp,
	// whose Solana mainnet-beta gates (blake3_syscall_enabled
	// HTW2pSyErTj4BV6KBM9NZ9VBUJVxt7sacNWcf76wtzb3, enable_big_mod_exp_syscall
	// EBq48m8irRKuE7ZnMTLvLg2UuGSqhe8s8oMqnmja1fJw) are not active. Staged:
	// in StagedProtocolFeatures, enabled on no chain, so the chain follows
	// mainnet; a later release enables it if Solana activates them.
	FeatureSVMCryptoSyscallsStaged = "svm-crypto-syscalls-staged"
)

// V329SVMSysvarFeatures are the v3.2.9 phase 4a switches.
var V329SVMSysvarFeatures = []string{
	FeatureSVMSysvarAccounts,
	FeatureSVMSysvarSyscalls,
	FeatureSVMCryptoSyscalls,
}
