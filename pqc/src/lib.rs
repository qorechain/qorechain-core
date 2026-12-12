//! QoreChain PQC Algorithm Agility Framework v0.6.0
//!
//! Provides post-quantum cryptographic primitives through a C FFI interface:
//! - Dilithium-5 (NIST FIPS 204) — digital signatures, security level 5
//! - ML-KEM-1024 (NIST FIPS 203) — key encapsulation, security level 5
//! - Quantum random beacon (ChaCha20 CSPRNG)
//!
//! The algorithm agility framework enables:
//! - Dynamic dispatch by algorithm ID for future extensibility
//! - Backward-compatible legacy exports for existing integrations
//! - Zero-copy FFI with pre-allocated output buffers

pub mod beacon;
pub mod dilithium;
pub mod error;
pub mod mlkem;
pub mod registry;
pub mod traits;

use std::ffi::CStr;
use std::ptr;
use std::slice;

use error::PQCError;
use registry::global_registry;

// ---------------------------------------------------------------------------
// Version & info
// ---------------------------------------------------------------------------

static VERSION: &CStr = c"0.6.0";
static ALGORITHMS: &CStr = c"dilithium5,mlkem1024";

/// Returns the library version string.
#[unsafe(no_mangle)]
pub extern "C" fn qore_pqc_version() -> *const std::ffi::c_char {
    ffi_guard_ptr(|| VERSION.as_ptr())
}

/// The SHA-256 of the source this library was built from (build.rs), as
/// "qorepqc-source-sha256=<hex>". The node refuses to start unless it equals
/// the digest compiled into the Go binary (v3.2.9, INCIDENT-VARIANTS V7).
static SOURCE_DIGEST: &str = concat!("qorepqc-source-sha256=", env!("QORE_SOURCE_DIGEST"), "\0");
/// The commit the library was built from ("qorepqc-source-commit=<id>").
static SOURCE_COMMIT: &str = concat!("qorepqc-source-commit=", env!("QORE_SOURCE_COMMIT"), "\0");

/// Returns the source fingerprint ("qorepqc-source-sha256=<hex>").
#[unsafe(no_mangle)]
pub extern "C" fn qore_pqc_source_digest() -> *const std::ffi::c_char {
    SOURCE_DIGEST.as_ptr().cast()
}

/// Returns the build commit ("qorepqc-source-commit=<id>").
#[unsafe(no_mangle)]
pub extern "C" fn qore_pqc_source_commit() -> *const std::ffi::c_char {
    SOURCE_COMMIT.as_ptr().cast()
}

/// Returns comma-separated list of supported algorithms.
#[unsafe(no_mangle)]
pub extern "C" fn qore_pqc_algorithms() -> *const std::ffi::c_char {
    ffi_guard_ptr(|| ALGORITHMS.as_ptr())
}

// ---------------------------------------------------------------------------
// Helper: no panic crosses the FFI boundary
// ---------------------------------------------------------------------------

/// Runs the body of an exported function and turns a panic into
/// `PQCError::InternalError`. A panic must never unwind into the caller (Go
/// over cgo): that aborts the process, which for the chain means a validator
/// stopped by one transaction. Nothing on these paths is meant to panic on
/// any input (every length is checked and every parse returns a Result); this
/// is the backstop for a dependency that does. It needs `panic = "unwind"`,
/// set in Cargo.toml for every profile.
fn ffi_guard<F: FnOnce() -> i32>(body: F) -> i32 {
    match std::panic::catch_unwind(std::panic::AssertUnwindSafe(body)) {
        Ok(code) => code,
        Err(_) => PQCError::InternalError.code(),
    }
}

/// `ffi_guard` for the functions that return a static string: null on panic.
fn ffi_guard_ptr<F: FnOnce() -> *const std::ffi::c_char>(body: F) -> *const std::ffi::c_char {
    std::panic::catch_unwind(std::panic::AssertUnwindSafe(body)).unwrap_or(ptr::null())
}

// ---------------------------------------------------------------------------
// Helper: safe slice construction from raw pointer + length
// ---------------------------------------------------------------------------

unsafe fn make_slice<'a>(ptr: *const u8, len: usize) -> Option<&'a [u8]> {
    if ptr.is_null() {
        return None;
    }
    Some(unsafe { slice::from_raw_parts(ptr, len) })
}

unsafe fn make_mut_slice<'a>(ptr: *mut u8, len: usize) -> Option<&'a mut [u8]> {
    if ptr.is_null() {
        return None;
    }
    Some(unsafe { slice::from_raw_parts_mut(ptr, len) })
}

// ---------------------------------------------------------------------------
// Legacy FFI exports (backward compatibility — used by existing bridge.go)
// ---------------------------------------------------------------------------

/// Legacy Dilithium-5 keygen.
#[unsafe(no_mangle)]
pub extern "C" fn qore_dilithium_keygen(
    pubkey_out: *mut u8,
    pubkey_len: *mut usize,
    privkey_out: *mut u8,
    privkey_len: *mut usize,
) -> i32 {
    ffi_guard(|| {
        if pubkey_out.is_null() || pubkey_len.is_null() || privkey_out.is_null() || privkey_len.is_null()
        {
            return PQCError::NullPointer.code();
        }

        let reg = global_registry();
        match reg.sig_keygen(traits::ALGORITHM_DILITHIUM5) {
            Ok((pk, sk)) => unsafe {
                if (*pubkey_len) < pk.len() {
                    return PQCError::BufferTooSmall.code();
                }
                if (*privkey_len) < sk.len() {
                    return PQCError::BufferTooSmall.code();
                }
                ptr::copy_nonoverlapping(pk.as_ptr(), pubkey_out, pk.len());
                *pubkey_len = pk.len();
                ptr::copy_nonoverlapping(sk.as_ptr(), privkey_out, sk.len());
                *privkey_len = sk.len();
                0
            },
            Err(e) => e.code(),
        }
    })
}

/// Legacy Dilithium-5 sign.
#[unsafe(no_mangle)]
pub extern "C" fn qore_dilithium_sign(
    privkey: *const u8,
    privkey_len: usize,
    message: *const u8,
    message_len: usize,
    sig_out: *mut u8,
    sig_len: *mut usize,
) -> i32 {
    ffi_guard(|| {
        let sk = match unsafe { make_slice(privkey, privkey_len) } {
            Some(s) => s,
            None => return PQCError::NullPointer.code(),
        };
        let msg = match unsafe { make_slice(message, message_len) } {
            Some(s) => s,
            None => return PQCError::NullPointer.code(),
        };
        if sig_out.is_null() || sig_len.is_null() {
            return PQCError::NullPointer.code();
        }

        let reg = global_registry();
        match reg.sig_sign(traits::ALGORITHM_DILITHIUM5, sk, msg) {
            Ok(sig) => unsafe {
                if (*sig_len) < sig.len() {
                    return PQCError::BufferTooSmall.code();
                }
                ptr::copy_nonoverlapping(sig.as_ptr(), sig_out, sig.len());
                *sig_len = sig.len();
                0
            },
            Err(e) => e.code(),
        }
    })
}

/// Legacy Dilithium-5 verify. Returns 1 if valid, 0 if invalid, negative on error.
#[unsafe(no_mangle)]
pub extern "C" fn qore_dilithium_verify(
    pubkey: *const u8,
    pubkey_len: usize,
    message: *const u8,
    message_len: usize,
    signature: *const u8,
    sig_len: usize,
) -> i32 {
    ffi_guard(|| {
        let pk = match unsafe { make_slice(pubkey, pubkey_len) } {
            Some(s) => s,
            None => return PQCError::NullPointer.code(),
        };
        let msg = match unsafe { make_slice(message, message_len) } {
            Some(s) => s,
            None => return PQCError::NullPointer.code(),
        };
        let sig = match unsafe { make_slice(signature, sig_len) } {
            Some(s) => s,
            None => return PQCError::NullPointer.code(),
        };

        let reg = global_registry();
        match reg.sig_verify(traits::ALGORITHM_DILITHIUM5, pk, msg, sig) {
            Ok(true) => 1,
            Ok(false) => 0,
            Err(e) => e.code(),
        }
    })
}

/// Legacy ML-KEM-1024 keygen.
#[unsafe(no_mangle)]
pub extern "C" fn qore_mlkem_keygen(
    pubkey_out: *mut u8,
    pubkey_len: *mut usize,
    privkey_out: *mut u8,
    privkey_len: *mut usize,
) -> i32 {
    ffi_guard(|| {
        if pubkey_out.is_null() || pubkey_len.is_null() || privkey_out.is_null() || privkey_len.is_null()
        {
            return PQCError::NullPointer.code();
        }

        let reg = global_registry();
        match reg.kem_keygen(traits::ALGORITHM_MLKEM1024) {
            Ok((pk, sk)) => unsafe {
                if (*pubkey_len) < pk.len() {
                    return PQCError::BufferTooSmall.code();
                }
                if (*privkey_len) < sk.len() {
                    return PQCError::BufferTooSmall.code();
                }
                ptr::copy_nonoverlapping(pk.as_ptr(), pubkey_out, pk.len());
                *pubkey_len = pk.len();
                ptr::copy_nonoverlapping(sk.as_ptr(), privkey_out, sk.len());
                *privkey_len = sk.len();
                0
            },
            Err(e) => e.code(),
        }
    })
}

/// Legacy ML-KEM-1024 encapsulate.
#[unsafe(no_mangle)]
pub extern "C" fn qore_mlkem_encapsulate(
    pubkey: *const u8,
    pubkey_len: usize,
    ciphertext_out: *mut u8,
    ciphertext_len: *mut usize,
    shared_secret_out: *mut u8,
    shared_secret_len: *mut usize,
) -> i32 {
    ffi_guard(|| {
        let pk = match unsafe { make_slice(pubkey, pubkey_len) } {
            Some(s) => s,
            None => return PQCError::NullPointer.code(),
        };
        if ciphertext_out.is_null()
            || ciphertext_len.is_null()
            || shared_secret_out.is_null()
            || shared_secret_len.is_null()
        {
            return PQCError::NullPointer.code();
        }

        let reg = global_registry();
        match reg.kem_encapsulate(traits::ALGORITHM_MLKEM1024, pk) {
            Ok((ct, ss)) => unsafe {
                if (*ciphertext_len) < ct.len() {
                    return PQCError::BufferTooSmall.code();
                }
                if (*shared_secret_len) < ss.len() {
                    return PQCError::BufferTooSmall.code();
                }
                ptr::copy_nonoverlapping(ct.as_ptr(), ciphertext_out, ct.len());
                *ciphertext_len = ct.len();
                ptr::copy_nonoverlapping(ss.as_ptr(), shared_secret_out, ss.len());
                *shared_secret_len = ss.len();
                0
            },
            Err(e) => e.code(),
        }
    })
}

/// Legacy ML-KEM-1024 decapsulate.
#[unsafe(no_mangle)]
pub extern "C" fn qore_mlkem_decapsulate(
    privkey: *const u8,
    privkey_len: usize,
    ciphertext: *const u8,
    ciphertext_len: usize,
    shared_secret_out: *mut u8,
    shared_secret_len: *mut usize,
) -> i32 {
    ffi_guard(|| {
        let sk = match unsafe { make_slice(privkey, privkey_len) } {
            Some(s) => s,
            None => return PQCError::NullPointer.code(),
        };
        let ct = match unsafe { make_slice(ciphertext, ciphertext_len) } {
            Some(s) => s,
            None => return PQCError::NullPointer.code(),
        };
        if shared_secret_out.is_null() || shared_secret_len.is_null() {
            return PQCError::NullPointer.code();
        }

        let reg = global_registry();
        match reg.kem_decapsulate(traits::ALGORITHM_MLKEM1024, sk, ct) {
            Ok(ss) => unsafe {
                if (*shared_secret_len) < ss.len() {
                    return PQCError::BufferTooSmall.code();
                }
                ptr::copy_nonoverlapping(ss.as_ptr(), shared_secret_out, ss.len());
                *shared_secret_len = ss.len();
                0
            },
            Err(e) => e.code(),
        }
    })
}

/// Legacy random beacon.
#[unsafe(no_mangle)]
pub extern "C" fn qore_random_beacon(
    seed: *const u8,
    seed_len: usize,
    epoch: u64,
    output: *mut u8,
    output_len: usize,
) -> i32 {
    ffi_guard(|| {
        let seed_slice = if seed.is_null() || seed_len == 0 {
            &[]
        } else {
            unsafe { slice::from_raw_parts(seed, seed_len) }
        };
        let out = match unsafe { make_mut_slice(output, output_len) } {
            Some(s) => s,
            None => return PQCError::NullPointer.code(),
        };

        match beacon::generate_beacon(seed_slice, epoch, out) {
            Ok(()) => 0,
            Err(e) => e.code(),
        }
    })
}

// ---------------------------------------------------------------------------
// NEW: Algorithm-aware FFI exports (v0.6.0 — Algorithm Agility Framework)
// ---------------------------------------------------------------------------

/// Algorithm-aware keygen. Dispatches to the correct algorithm by ID.
/// Works for both signature and KEM algorithms.
///
/// Returns 0 on success, negative error code on failure.
#[unsafe(no_mangle)]
pub extern "C" fn qore_pqc_keygen(
    algorithm_id: u32,
    pubkey_out: *mut u8,
    pubkey_len: *mut usize,
    privkey_out: *mut u8,
    privkey_len: *mut usize,
) -> i32 {
    ffi_guard(|| {
        if pubkey_out.is_null() || pubkey_len.is_null() || privkey_out.is_null() || privkey_len.is_null()
        {
            return PQCError::NullPointer.code();
        }

        let reg = global_registry();
        match reg.keygen(algorithm_id) {
            Ok((pk, sk)) => unsafe {
                if (*pubkey_len) < pk.len() {
                    return PQCError::BufferTooSmall.code();
                }
                if (*privkey_len) < sk.len() {
                    return PQCError::BufferTooSmall.code();
                }
                ptr::copy_nonoverlapping(pk.as_ptr(), pubkey_out, pk.len());
                *pubkey_len = pk.len();
                ptr::copy_nonoverlapping(sk.as_ptr(), privkey_out, sk.len());
                *privkey_len = sk.len();
                0
            },
            Err(e) => e.code(),
        }
    })
}

/// Algorithm-aware sign. Only valid for signature algorithms.
///
/// Returns 0 on success, negative error code on failure.
#[unsafe(no_mangle)]
pub extern "C" fn qore_pqc_sign(
    algorithm_id: u32,
    privkey: *const u8,
    privkey_len: usize,
    msg: *const u8,
    msg_len: usize,
    sig_out: *mut u8,
    sig_len: *mut usize,
) -> i32 {
    ffi_guard(|| {
        let sk = match unsafe { make_slice(privkey, privkey_len) } {
            Some(s) => s,
            None => return PQCError::NullPointer.code(),
        };
        let message = match unsafe { make_slice(msg, msg_len) } {
            Some(s) => s,
            None => return PQCError::NullPointer.code(),
        };
        if sig_out.is_null() || sig_len.is_null() {
            return PQCError::NullPointer.code();
        }

        let reg = global_registry();
        match reg.sig_sign(algorithm_id, sk, message) {
            Ok(sig) => unsafe {
                if (*sig_len) < sig.len() {
                    return PQCError::BufferTooSmall.code();
                }
                ptr::copy_nonoverlapping(sig.as_ptr(), sig_out, sig.len());
                *sig_len = sig.len();
                0
            },
            Err(e) => e.code(),
        }
    })
}

/// Algorithm-aware verify. Only valid for signature algorithms.
///
/// Returns 1 if valid, 0 if invalid, negative on error.
#[unsafe(no_mangle)]
pub extern "C" fn qore_pqc_verify(
    algorithm_id: u32,
    pubkey: *const u8,
    pubkey_len: usize,
    msg: *const u8,
    msg_len: usize,
    sig: *const u8,
    sig_len: usize,
) -> i32 {
    ffi_guard(|| {
        let pk = match unsafe { make_slice(pubkey, pubkey_len) } {
            Some(s) => s,
            None => return PQCError::NullPointer.code(),
        };
        let message = match unsafe { make_slice(msg, msg_len) } {
            Some(s) => s,
            None => return PQCError::NullPointer.code(),
        };
        let signature = match unsafe { make_slice(sig, sig_len) } {
            Some(s) => s,
            None => return PQCError::NullPointer.code(),
        };

        let reg = global_registry();
        match reg.sig_verify(algorithm_id, pk, message, signature) {
            Ok(true) => 1,
            Ok(false) => 0,
            Err(e) => e.code(),
        }
    })
}

/// Query algorithm metadata by ID.
///
/// Writes public key size, private key size, and output size (sig or ciphertext).
/// Returns 0 on success, negative error code if algorithm not found.
#[unsafe(no_mangle)]
pub extern "C" fn qore_pqc_algorithm_info(
    algorithm_id: u32,
    pubkey_size: *mut u32,
    privkey_size: *mut u32,
    output_size: *mut u32,
) -> i32 {
    ffi_guard(|| {
        if pubkey_size.is_null() || privkey_size.is_null() || output_size.is_null() {
            return PQCError::NullPointer.code();
        }

        let reg = global_registry();
        match reg.algorithm_info(algorithm_id) {
            Some(info) => unsafe {
                *pubkey_size = info.pubkey_size;
                *privkey_size = info.privkey_size;
                *output_size = info.output_size;
                0
            },
            None => PQCError::InvalidAlgorithm.code(),
        }
    })
}

/// List all supported algorithm IDs.
///
/// Writes algorithm IDs to ids_out and sets count to the number written.
/// If ids_out is null, only sets count (for buffer sizing).
/// Returns 0 on success.
#[unsafe(no_mangle)]
pub extern "C" fn qore_pqc_list_algorithms(ids_out: *mut u32, count: *mut usize) -> i32 {
    ffi_guard(|| {
        if count.is_null() {
            return PQCError::NullPointer.code();
        }

        let reg = global_registry();
        let algos = reg.supported_algorithms();

        // SECURITY: the caller's count is the capacity of ids_out. Read it
        // before it is overwritten with the number of algorithms; reading it
        // after made the bound the list's own length, not the buffer's.
        let capacity = unsafe { *count };
        unsafe {
            *count = algos.len();
        }

        if !ids_out.is_null() {
            let write_count = algos.len().min(capacity);
            for (i, &id) in algos.iter().take(write_count).enumerate() {
                unsafe {
                    *ids_out.add(i) = id;
                }
            }
            unsafe {
                *count = write_count;
            }
        }

        0
    })
}

// ---------------------------------------------------------------------------
// Tests for FFI exports
// ---------------------------------------------------------------------------

#[cfg(test)]
mod ffi_tests {
    use super::*;

    #[test]
    fn test_version() {
        let v = qore_pqc_version();
        let s = unsafe { CStr::from_ptr(v) }.to_str().unwrap();
        assert_eq!(s, "0.6.0");
    }

    #[test]
    fn test_algorithms_string() {
        let a = qore_pqc_algorithms();
        let s = unsafe { CStr::from_ptr(a) }.to_str().unwrap();
        assert!(s.contains("dilithium5"));
        assert!(s.contains("mlkem1024"));
    }

    #[test]
    fn test_legacy_dilithium_roundtrip() {
        let mut pk = vec![0u8; 2592];
        let mut sk = vec![0u8; 4896];
        let mut pk_len: usize = pk.len();
        let mut sk_len: usize = sk.len();

        let ret = qore_dilithium_keygen(
            pk.as_mut_ptr(),
            &mut pk_len,
            sk.as_mut_ptr(),
            &mut sk_len,
        );
        assert_eq!(ret, 0);
        assert_eq!(pk_len, 2592);
        assert_eq!(sk_len, 4896);

        let msg = b"legacy test";
        let mut sig = vec![0u8; 4627];
        let mut sig_len: usize = sig.len();
        let ret = qore_dilithium_sign(
            sk.as_ptr(),
            sk_len,
            msg.as_ptr(),
            msg.len(),
            sig.as_mut_ptr(),
            &mut sig_len,
        );
        assert_eq!(ret, 0);
        assert_eq!(sig_len, 4627);

        let ret = qore_dilithium_verify(
            pk.as_ptr(),
            pk_len,
            msg.as_ptr(),
            msg.len(),
            sig.as_ptr(),
            sig_len,
        );
        assert_eq!(ret, 1);
    }

    #[test]
    fn test_legacy_mlkem_roundtrip() {
        let mut pk = vec![0u8; 1568];
        let mut sk = vec![0u8; 3168];
        let mut pk_len: usize = pk.len();
        let mut sk_len: usize = sk.len();

        let ret = qore_mlkem_keygen(
            pk.as_mut_ptr(),
            &mut pk_len,
            sk.as_mut_ptr(),
            &mut sk_len,
        );
        assert_eq!(ret, 0);

        let mut ct = vec![0u8; 1568];
        let mut ss1 = vec![0u8; 32];
        let mut ct_len: usize = ct.len();
        let mut ss_len: usize = ss1.len();
        let ret = qore_mlkem_encapsulate(
            pk.as_ptr(),
            pk_len,
            ct.as_mut_ptr(),
            &mut ct_len,
            ss1.as_mut_ptr(),
            &mut ss_len,
        );
        assert_eq!(ret, 0);

        let mut ss2 = vec![0u8; 32];
        let mut ss2_len: usize = ss2.len();
        let ret = qore_mlkem_decapsulate(
            sk.as_ptr(),
            sk_len,
            ct.as_ptr(),
            ct_len,
            ss2.as_mut_ptr(),
            &mut ss2_len,
        );
        assert_eq!(ret, 0);
        assert_eq!(&ss1[..ss_len], &ss2[..ss2_len]);
    }

    #[test]
    fn test_new_api_keygen_dilithium() {
        let mut pk = vec![0u8; 2592];
        let mut sk = vec![0u8; 4896];
        let mut pk_len: usize = pk.len();
        let mut sk_len: usize = sk.len();

        let ret = qore_pqc_keygen(1, pk.as_mut_ptr(), &mut pk_len, sk.as_mut_ptr(), &mut sk_len);
        assert_eq!(ret, 0);
        assert_eq!(pk_len, 2592);
        assert_eq!(sk_len, 4896);
    }

    #[test]
    fn test_new_api_keygen_mlkem() {
        let mut pk = vec![0u8; 1568];
        let mut sk = vec![0u8; 3168];
        let mut pk_len: usize = pk.len();
        let mut sk_len: usize = sk.len();

        let ret = qore_pqc_keygen(2, pk.as_mut_ptr(), &mut pk_len, sk.as_mut_ptr(), &mut sk_len);
        assert_eq!(ret, 0);
        assert_eq!(pk_len, 1568);
        assert_eq!(sk_len, 3168);
    }

    #[test]
    fn test_new_api_sign_verify() {
        let mut pk = vec![0u8; 2592];
        let mut sk = vec![0u8; 4896];
        let mut pk_len: usize = pk.len();
        let mut sk_len: usize = sk.len();
        qore_pqc_keygen(1, pk.as_mut_ptr(), &mut pk_len, sk.as_mut_ptr(), &mut sk_len);

        let msg = b"algorithm-aware test";
        let mut sig = vec![0u8; 4627];
        let mut sig_len: usize = sig.len();
        let ret = qore_pqc_sign(
            1,
            sk.as_ptr(),
            sk_len,
            msg.as_ptr(),
            msg.len(),
            sig.as_mut_ptr(),
            &mut sig_len,
        );
        assert_eq!(ret, 0);

        let ret = qore_pqc_verify(
            1,
            pk.as_ptr(),
            pk_len,
            msg.as_ptr(),
            msg.len(),
            sig.as_ptr(),
            sig_len,
        );
        assert_eq!(ret, 1); // verified
    }

    #[test]
    fn test_new_api_invalid_algorithm() {
        let mut pk = vec![0u8; 10];
        let mut sk = vec![0u8; 10];
        let mut pk_len: usize = 0;
        let mut sk_len: usize = 0;
        let ret = qore_pqc_keygen(99, pk.as_mut_ptr(), &mut pk_len, sk.as_mut_ptr(), &mut sk_len);
        assert_eq!(ret, PQCError::InvalidAlgorithm.code());
    }

    #[test]
    fn test_algorithm_info() {
        let mut pubkey_size: u32 = 0;
        let mut privkey_size: u32 = 0;
        let mut output_size: u32 = 0;

        let ret = qore_pqc_algorithm_info(1, &mut pubkey_size, &mut privkey_size, &mut output_size);
        assert_eq!(ret, 0);
        assert_eq!(pubkey_size, 2592);
        assert_eq!(privkey_size, 4896);
        assert_eq!(output_size, 4627);

        let ret = qore_pqc_algorithm_info(2, &mut pubkey_size, &mut privkey_size, &mut output_size);
        assert_eq!(ret, 0);
        assert_eq!(pubkey_size, 1568);
        assert_eq!(privkey_size, 3168);
        assert_eq!(output_size, 1568);

        let ret = qore_pqc_algorithm_info(99, &mut pubkey_size, &mut privkey_size, &mut output_size);
        assert!(ret < 0);
    }

    #[test]
    fn test_list_algorithms() {
        let mut count: usize = 0;
        let ret = qore_pqc_list_algorithms(ptr::null_mut(), &mut count);
        assert_eq!(ret, 0);
        assert_eq!(count, 2);

        let mut ids = vec![0u32; count];
        let ret = qore_pqc_list_algorithms(ids.as_mut_ptr(), &mut count);
        assert_eq!(ret, 0);
        assert!(ids.contains(&1)); // Dilithium-5
        assert!(ids.contains(&2)); // ML-KEM-1024
    }

    // A panic inside an exported function comes back as InternalError.
    #[test]
    fn test_ffi_guard_turns_a_panic_into_an_error() {
        let code = ffi_guard(|| panic!("simulated dependency panic"));
        assert_eq!(code, PQCError::InternalError.code());
        assert_eq!(ffi_guard(|| 1), 1);
        assert!(ffi_guard_ptr(|| panic!("simulated")).is_null());
    }

    // The list call honours the caller's capacity.
    #[test]
    fn test_list_algorithms_respects_capacity() {
        let mut ids = [0u32; 1];
        let mut count: usize = 1;
        assert_eq!(qore_pqc_list_algorithms(ids.as_mut_ptr(), &mut count), 0);
        assert_eq!(count, 1);
    }

    // Small deterministic generator so the test needs no extra dependency.
    struct XorShift(u64);
    impl XorShift {
        fn next(&mut self) -> u64 {
            self.0 ^= self.0 << 13;
            self.0 ^= self.0 >> 7;
            self.0 ^= self.0 << 17;
            self.0
        }
        fn bytes(&mut self, n: usize) -> Vec<u8> {
            (0..n).map(|_| self.next() as u8).collect()
        }
    }

    // Random lengths and random contents through every exported function that
    // takes caller-sized input: an error code or a verdict, never a panic.
    #[test]
    fn test_fuzz_exported_functions_with_random_inputs() {
        let mut r = XorShift(0x9e37_79b9_7f4a_7c15);
        let mut pk = vec![0u8; 2592];
        let mut sk = vec![0u8; 4896];
        let (mut pk_len, mut sk_len) = (pk.len(), sk.len());
        assert_eq!(qore_pqc_keygen(1, pk.as_mut_ptr(), &mut pk_len, sk.as_mut_ptr(), &mut sk_len), 0);
        let msg = b"fuzz";
        let lens = [0usize, 1, 31, 32, 1567, 1568, 1569, 2591, 2592, 2593, 3168, 4626, 4627, 4628, 4896, 9000];
        for round in 0..200 {
            let pl = if round % 2 == 0 { 2592 } else { lens[(r.next() as usize) % lens.len()] };
            let sl = if round % 3 == 0 { 4627 } else { lens[(r.next() as usize) % lens.len()] };
            let p = if round % 5 == 0 { pk.clone() } else { r.bytes(pl.max(1)) };
            let p = &p[..pl.min(p.len())];
            let sig = r.bytes(sl.max(1));
            let sig = &sig[..sl];
            for algo in [0u32, 1, 2, 3, u32::MAX] {
                let ret = qore_pqc_verify(algo, p.as_ptr(), p.len(), msg.as_ptr(), msg.len(), sig.as_ptr(), sig.len());
                assert!(ret == 0 || ret == 1 || ret < 0, "verify returned {ret}");
                if algo != 1 || p.len() != 2592 || sig.len() != 4627 {
                    assert!(ret < 0, "verify accepted algo {algo} pk {} sig {}", p.len(), sig.len());
                }
                // A random signature never verifies.
                if algo == 1 && p.len() == 2592 && sig.len() == 4627 {
                    assert_ne!(ret, 1);
                }
            }
            let ret = qore_dilithium_verify(p.as_ptr(), p.len(), msg.as_ptr(), msg.len(), sig.as_ptr(), sig.len());
            assert!(ret == 0 || ret < 0);

            let mut out = vec![0u8; 8192];
            let mut out_len = out.len();
            let ret = qore_pqc_sign(1, sig.as_ptr(), sig.len(), msg.as_ptr(), msg.len(), out.as_mut_ptr(), &mut out_len);
            assert!(ret == 0 || ret < 0);

            let mut ct = vec![0u8; 1568];
            let mut ss = vec![0u8; 32];
            let (mut ct_len, mut ss_len) = (ct.len(), ss.len());
            let ret = qore_mlkem_encapsulate(p.as_ptr(), p.len(), ct.as_mut_ptr(), &mut ct_len, ss.as_mut_ptr(), &mut ss_len);
            assert!(ret == 0 || ret < 0);
            let mut ss_len = ss.len();
            let ret = qore_mlkem_decapsulate(sig.as_ptr(), sig.len(), p.as_ptr(), p.len(), ss.as_mut_ptr(), &mut ss_len);
            assert!(ret == 0 || ret < 0);
        }
    }

    #[test]
    fn test_random_beacon() {
        let seed = b"beacon_seed";
        let mut output = [0u8; 32];
        let ret = qore_random_beacon(
            seed.as_ptr(),
            seed.len(),
            42,
            output.as_mut_ptr(),
            output.len(),
        );
        assert_eq!(ret, 0);
        assert_ne!(output, [0u8; 32]);
    }
}

#[cfg(test)]
mod source_fingerprint_tests {
    use std::ffi::CStr;

    // v3.2.9 (INCIDENT-VARIANTS V7): the library reports the SHA-256 of its
    // source in the marker form the Go side and the release scripts parse.
    #[test]
    fn source_fingerprint_is_exported() {
        let d = unsafe { CStr::from_ptr(super::qore_pqc_source_digest()) }.to_str().unwrap();
        let hex = d.strip_prefix("qorepqc-source-sha256=").expect("marker");
        assert_eq!(hex.len(), 64);
        assert!(hex.bytes().all(|b| b.is_ascii_hexdigit() && !b.is_ascii_uppercase()));
        let c = unsafe { CStr::from_ptr(super::qore_pqc_source_commit()) }.to_str().unwrap();
        assert!(c.starts_with("qorepqc-source-commit=") && c.len() > "qorepqc-source-commit=".len());
    }
}
