#ifndef QORE_SVM_BRIDGE_H
#define QORE_SVM_BRIDGE_H

#include <stdint.h>
#include <stddef.h>

// Version
const char* qore_svm_version(void);
/* Source fingerprint (v3.2.9): "qoresvm-source-sha256=<hex>" and "qoresvm-source-commit=<id>". */
const char* qore_svm_source_digest(void);
const char* qore_svm_source_commit(void);

// Lifecycle
void* qore_svm_init(uint64_t compute_budget);
void qore_svm_free(void* handle);

// Validation
int32_t qore_svm_validate_elf(const uint8_t* elf_bytes, size_t elf_len);
int32_t qore_svm_validate_elf_full(const uint8_t* elf_bytes, size_t elf_len);
// v3.2.9: full validation against the syscalls of the program's ABI
// (0 legacy, 1 Solana).
int32_t qore_svm_validate_elf_abi(const uint8_t* elf_bytes, size_t elf_len, uint32_t abi);
// v3.2.9 (svm-deploy-sbpf-versions): validation as Agave's deployment
// (SBPF v0..v3, reject_broken_elfs) against the syscalls of the v3 flags.
int32_t qore_svm_validate_elf_deploy(const uint8_t* elf_bytes, size_t elf_len, uint32_t abi, uint64_t flags);
uint64_t qore_svm_known_flags(void);

// Execution — input_data is mutable (program may modify the input region).
int32_t qore_svm_execute(
    const uint8_t* elf_bytes, size_t elf_len,
    uint8_t* input_data, size_t input_len,
    uint64_t compute_budget,
    uint8_t* result_out, size_t* result_cap);

// Execution with a CPI program registry (programs: count[u64] then
// count*{id[32]|elf_len[u64]|elf_bytes}) enabling BPF->BPF cross-program calls.
int32_t qore_svm_execute_with_programs(
    const uint8_t* elf_bytes, size_t elf_len,
    uint8_t* input_data, size_t input_len,
    const uint8_t* programs, size_t programs_len,
    uint64_t compute_budget,
    uint8_t* result_out, size_t* result_cap);

// Deployment (stub — returns error until program store is implemented)
int32_t qore_svm_deploy_program(
    const uint8_t* elf_bytes, size_t elf_len,
    uint8_t* program_id_out);

// Built-in programs for genesis initialization
int32_t qore_svm_get_builtin_programs(
    uint8_t* out, size_t out_cap, size_t* out_len);

// V2 execution with full account context
int32_t qore_svm_execute_v2(
    const uint8_t* elf_bytes, size_t elf_len,
    uint8_t* input_data, size_t input_len,
    uint64_t compute_budget,
    int64_t block_time,
    uint8_t* result_out, size_t result_cap,
    size_t* result_len,
    void* callback_ctx,
    int32_t (*sysvar_callback)(void* ctx, uint32_t sysvar_id,
                                uint8_t* out, size_t out_cap, size_t* out_len));

// V2 execution with full account context plus a CPI program registry
// (programs: count[u64] then count*{id[32]|elf_len[u64]|elf_bytes}) enabling
// BPF->BPF cross-program invocation from the Solana-compatible execution path.
int32_t qore_svm_execute_v2_with_programs(
    const uint8_t* elf_bytes, size_t elf_len,
    uint8_t* input_data, size_t input_len,
    const uint8_t* programs, size_t programs_len,
    uint64_t compute_budget,
    int64_t block_time,
    uint8_t* result_out, size_t result_cap,
    size_t* result_len);

// Same as qore_svm_execute_v2_with_programs, with syscalls charged by the
// bytes they touch (v3.2.5, svm-compute-gas).
int32_t qore_svm_execute_v2_metered(
    const uint8_t* elf_bytes, size_t elf_len,
    uint8_t* input_data, size_t input_len,
    const uint8_t* programs, size_t programs_len,
    uint64_t compute_budget,
    int64_t block_time,
    uint8_t* result_out, size_t result_cap,
    size_t* result_len);

// v3 (v3.2.8): native or BPF execution with the v3.2.8 switches as flags
// (FLAG_* in rust/qoresvm/src/lib.rs). sysvars is 49 bytes (slot, epoch,
// leader_schedule_epoch, epoch_start_timestamp, lamports_per_byte_year,
// exemption_threshold bits, all u64/i64 LE, then burn_percent u8), required
// with FLAG_CONSENSUS_SYSVARS. elf_bytes may be null for a native program.
int32_t qore_svm_execute_v3(
    const uint8_t* elf_bytes, size_t elf_len,
    uint8_t* input_data, size_t input_len,
    const uint8_t* programs, size_t programs_len,
    uint64_t compute_budget,
    int64_t block_time,
    uint64_t flags,
    const uint8_t* sysvars, size_t sysvars_len,
    uint8_t* result_out, size_t result_cap,
    size_t* result_len);

// Native program execution (no BPF)
int32_t qore_svm_execute_native(
    const uint8_t* program_id,
    uint8_t* input_data, size_t input_len,
    int64_t block_time,
    uint8_t* result_out, size_t result_cap,
    size_t* result_len);

#endif
