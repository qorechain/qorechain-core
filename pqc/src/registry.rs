use crate::dilithium::Dilithium5;
use crate::error::PQCError;
use crate::mlkem::MLKEM1024;
use crate::traits::*;

/// Algorithm registry — central dispatch for PQC operations.
///
/// Holds static instances of all supported algorithms. Dispatch is by
/// algorithm ID (u32) for zero-overhead lookup via match rather than
/// dynamic trait objects, keeping the hot path (verify) branch-free.
pub struct AlgorithmRegistry {
    dilithium5: Dilithium5,
    mlkem1024: MLKEM1024,
}

/// Metadata about a supported algorithm (returned through FFI).
#[repr(C)]
pub struct AlgorithmMeta {
    pub id: u32,
    pub pubkey_size: u32,
    pub privkey_size: u32,
    /// For signature algorithms: signature size. For KEM: ciphertext size.
    pub output_size: u32,
}

impl AlgorithmRegistry {
    pub fn new() -> Self {
        Self {
            dilithium5: Dilithium5,
            mlkem1024: MLKEM1024,
        }
    }

    /// List all supported algorithm IDs.
    pub fn supported_algorithms(&self) -> &'static [u32] {
        static ALGOS: [u32; 2] = [ALGORITHM_DILITHIUM5, ALGORITHM_MLKEM1024];
        &ALGOS
    }

    /// Get metadata for an algorithm. Returns None if unsupported.
    pub fn algorithm_info(&self, id: u32) -> Option<AlgorithmMeta> {
        match id {
            ALGORITHM_DILITHIUM5 => Some(AlgorithmMeta {
                id,
                pubkey_size: self.dilithium5.public_key_size() as u32,
                privkey_size: self.dilithium5.private_key_size() as u32,
                output_size: self.dilithium5.signature_size() as u32,
            }),
            ALGORITHM_MLKEM1024 => Some(AlgorithmMeta {
                id,
                pubkey_size: self.mlkem1024.public_key_size() as u32,
                privkey_size: self.mlkem1024.private_key_size() as u32,
                output_size: self.mlkem1024.ciphertext_size() as u32,
            }),
            _ => None,
        }
    }

    // ---- Signature dispatch ----

    /// Generate a keypair for a signature algorithm.
    pub fn sig_keygen(&self, algorithm_id: u32) -> Result<(Vec<u8>, Vec<u8>), PQCError> {
        match algorithm_id {
            ALGORITHM_DILITHIUM5 => self.dilithium5.keygen(),
            _ => Err(PQCError::InvalidAlgorithm),
        }
    }

    /// Sign a message using the specified signature algorithm.
    pub fn sig_sign(
        &self,
        algorithm_id: u32,
        privkey: &[u8],
        message: &[u8],
    ) -> Result<Vec<u8>, PQCError> {
        match algorithm_id {
            ALGORITHM_DILITHIUM5 => self.dilithium5.sign(privkey, message),
            _ => Err(PQCError::InvalidAlgorithm),
        }
    }

    /// Verify a signature using the specified signature algorithm.
    pub fn sig_verify(
        &self,
        algorithm_id: u32,
        pubkey: &[u8],
        message: &[u8],
        signature: &[u8],
    ) -> Result<bool, PQCError> {
        match algorithm_id {
            ALGORITHM_DILITHIUM5 => self.dilithium5.verify(pubkey, message, signature),
            _ => Err(PQCError::InvalidAlgorithm),
        }
    }

    // ---- KEM dispatch ----

    /// Generate a keypair for a KEM algorithm.
    pub fn kem_keygen(&self, algorithm_id: u32) -> Result<(Vec<u8>, Vec<u8>), PQCError> {
        match algorithm_id {
            ALGORITHM_MLKEM1024 => self.mlkem1024.keygen(),
            _ => Err(PQCError::InvalidAlgorithm),
        }
    }

    /// Encapsulate using a KEM algorithm. Returns (ciphertext, shared_secret).
    pub fn kem_encapsulate(
        &self,
        algorithm_id: u32,
        pubkey: &[u8],
    ) -> Result<(Vec<u8>, Vec<u8>), PQCError> {
        match algorithm_id {
            ALGORITHM_MLKEM1024 => self.mlkem1024.encapsulate(pubkey),
            _ => Err(PQCError::InvalidAlgorithm),
        }
    }

    /// Decapsulate using a KEM algorithm. Returns shared_secret.
    pub fn kem_decapsulate(
        &self,
        algorithm_id: u32,
        privkey: &[u8],
        ciphertext: &[u8],
    ) -> Result<Vec<u8>, PQCError> {
        match algorithm_id {
            ALGORITHM_MLKEM1024 => self.mlkem1024.decapsulate(privkey, ciphertext),
            _ => Err(PQCError::InvalidAlgorithm),
        }
    }

    // ---- Unified keygen (dispatches to sig or kem based on algorithm ID) ----

    /// Generate a keypair for any supported algorithm (signature or KEM).
    pub fn keygen(&self, algorithm_id: u32) -> Result<(Vec<u8>, Vec<u8>), PQCError> {
        match algorithm_id {
            ALGORITHM_DILITHIUM5 => self.dilithium5.keygen(),
            ALGORITHM_MLKEM1024 => self.mlkem1024.keygen(),
            _ => Err(PQCError::InvalidAlgorithm),
        }
    }
}

impl Default for AlgorithmRegistry {
    fn default() -> Self {
        Self::new()
    }
}

/// Global singleton — initialized once, used for FFI dispatch.
/// Thread-safe because all algorithm implementations are stateless.
static REGISTRY: std::sync::LazyLock<AlgorithmRegistry> =
    std::sync::LazyLock::new(AlgorithmRegistry::new);

/// Access the global algorithm registry.
pub fn global_registry() -> &'static AlgorithmRegistry {
    &REGISTRY
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_registry_supported_algorithms() {
        let reg = AlgorithmRegistry::new();
        let algos = reg.supported_algorithms();
        assert_eq!(algos.len(), 2);
        assert!(algos.contains(&ALGORITHM_DILITHIUM5));
        assert!(algos.contains(&ALGORITHM_MLKEM1024));
    }

    #[test]
    fn test_registry_algorithm_info() {
        let reg = AlgorithmRegistry::new();
        let info = reg.algorithm_info(ALGORITHM_DILITHIUM5).unwrap();
        assert_eq!(info.id, 1);
        assert_eq!(info.pubkey_size, 2592);
        assert_eq!(info.privkey_size, 4896);
        assert_eq!(info.output_size, 4627);

        let info = reg.algorithm_info(ALGORITHM_MLKEM1024).unwrap();
        assert_eq!(info.id, 2);
        assert_eq!(info.pubkey_size, 1568);
        assert_eq!(info.privkey_size, 3168);
        assert_eq!(info.output_size, 1568);

        assert!(reg.algorithm_info(99).is_none());
    }

    #[test]
    fn test_registry_sig_dispatch() {
        let reg = AlgorithmRegistry::new();
        let (pk, sk) = reg.sig_keygen(ALGORITHM_DILITHIUM5).unwrap();
        let sig = reg.sig_sign(ALGORITHM_DILITHIUM5, &sk, b"test").unwrap();
        assert!(reg.sig_verify(ALGORITHM_DILITHIUM5, &pk, b"test", &sig).unwrap());
    }

    #[test]
    fn test_registry_kem_dispatch() {
        let reg = AlgorithmRegistry::new();
        let (pk, sk) = reg.kem_keygen(ALGORITHM_MLKEM1024).unwrap();
        let (ct, ss1) = reg.kem_encapsulate(ALGORITHM_MLKEM1024, &pk).unwrap();
        let ss2 = reg.kem_decapsulate(ALGORITHM_MLKEM1024, &sk, &ct).unwrap();
        assert_eq!(ss1, ss2);
    }

    #[test]
    fn test_registry_invalid_algorithm() {
        let reg = AlgorithmRegistry::new();
        assert!(matches!(reg.sig_keygen(99), Err(PQCError::InvalidAlgorithm)));
        assert!(matches!(reg.sig_sign(99, &[], &[]), Err(PQCError::InvalidAlgorithm)));
        assert!(matches!(reg.sig_verify(99, &[], &[], &[]), Err(PQCError::InvalidAlgorithm)));
        assert!(matches!(reg.kem_keygen(99), Err(PQCError::InvalidAlgorithm)));
    }

    #[test]
    fn test_registry_cross_category_rejection() {
        let reg = AlgorithmRegistry::new();
        // Dilithium is a sig algorithm, not KEM
        assert!(matches!(reg.kem_keygen(ALGORITHM_DILITHIUM5), Err(PQCError::InvalidAlgorithm)));
        // MLKEM is a KEM algorithm, not sig
        assert!(matches!(reg.sig_keygen(ALGORITHM_MLKEM1024), Err(PQCError::InvalidAlgorithm)));
    }

    #[test]
    fn test_global_registry() {
        let reg = global_registry();
        assert_eq!(reg.supported_algorithms().len(), 2);
    }
}
