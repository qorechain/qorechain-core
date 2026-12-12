use crate::error::PQCError;

/// Algorithm category identifiers (matches Go AlgorithmID constants).
pub const ALGORITHM_UNSPECIFIED: u32 = 0;
pub const ALGORITHM_DILITHIUM5: u32 = 1;
pub const ALGORITHM_MLKEM1024: u32 = 2;

/// Trait for post-quantum digital signature schemes.
///
/// Implementations must be deterministic for keygen (given seed) and
/// produce compact signatures optimized for on-chain storage.
pub trait PQCSignatureScheme: Send + Sync {
    /// Generate a new keypair. Returns (public_key, private_key).
    fn keygen(&self) -> Result<(Vec<u8>, Vec<u8>), PQCError>;

    /// Sign a message with the private key. Returns the signature.
    fn sign(&self, privkey: &[u8], message: &[u8]) -> Result<Vec<u8>, PQCError>;

    /// Verify a signature against a public key and message.
    /// Returns true if valid, false if invalid (not an error).
    fn verify(&self, pubkey: &[u8], message: &[u8], signature: &[u8]) -> Result<bool, PQCError>;

    /// Returns the algorithm ID for dispatch.
    fn algorithm_id(&self) -> u32;

    /// Returns the fixed public key size in bytes.
    fn public_key_size(&self) -> usize;

    /// Returns the fixed private key size in bytes.
    fn private_key_size(&self) -> usize;

    /// Returns the maximum signature size in bytes.
    fn signature_size(&self) -> usize;
}

/// Trait for post-quantum key encapsulation mechanisms (KEM).
///
/// Used for hybrid key exchange — the shared secret is combined with
/// a classical DH secret for defense-in-depth.
pub trait PQCKEMScheme: Send + Sync {
    /// Generate a new KEM keypair. Returns (public_key, private_key).
    fn keygen(&self) -> Result<(Vec<u8>, Vec<u8>), PQCError>;

    /// Encapsulate: generate (ciphertext, shared_secret) from a public key.
    fn encapsulate(&self, pubkey: &[u8]) -> Result<(Vec<u8>, Vec<u8>), PQCError>;

    /// Decapsulate: recover the shared_secret from a private key and ciphertext.
    fn decapsulate(&self, privkey: &[u8], ciphertext: &[u8]) -> Result<Vec<u8>, PQCError>;

    /// Returns the algorithm ID for dispatch.
    fn algorithm_id(&self) -> u32;

    /// Returns the fixed public key size in bytes.
    fn public_key_size(&self) -> usize;

    /// Returns the fixed private key size in bytes.
    fn private_key_size(&self) -> usize;

    /// Returns the fixed ciphertext size in bytes.
    fn ciphertext_size(&self) -> usize;

    /// Returns the shared secret size in bytes.
    fn shared_secret_size(&self) -> usize;
}
