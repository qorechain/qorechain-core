use hkdf::Hkdf;
use rand::rngs::ChaCha20Rng;
use rand::prelude::*;
use sha2::Sha256;

use crate::error::PQCError;

/// Quantum-resistant random beacon.
///
/// Uses ChaCha20 CSPRNG seeded via HKDF-SHA256 from the provided seed
/// and epoch counter. When no seed is provided, uses OS entropy.
pub fn generate_beacon(seed: &[u8], epoch: u64, output: &mut [u8]) -> Result<(), PQCError> {
    let mut rng = if seed.is_empty() {
        ChaCha20Rng::from_rng(&mut rand::rng())
    } else {
        // Derive a 32-byte key via HKDF-SHA256 (salt = epoch, IKM = seed)
        let mut key = [0u8; 32];
        let epoch_bytes = epoch.to_be_bytes(); // SECURITY: Use big-endian for standard convention
        let hk = Hkdf::<Sha256>::new(Some(&epoch_bytes), seed);
        hk.expand(b"qorechain-beacon-v1", &mut key)
            .map_err(|_| PQCError::InternalError)?;
        ChaCha20Rng::from_seed(key)
    };

    rng.fill_bytes(output);
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_beacon_with_seed() {
        let mut out1 = [0u8; 32];
        let mut out2 = [0u8; 32];
        generate_beacon(b"test_seed", 1, &mut out1).unwrap();
        generate_beacon(b"test_seed", 1, &mut out2).unwrap();
        // Same seed + epoch = same output (deterministic)
        assert_eq!(out1, out2);
    }

    #[test]
    fn test_beacon_different_epoch() {
        let mut out1 = [0u8; 32];
        let mut out2 = [0u8; 32];
        generate_beacon(b"test_seed", 1, &mut out1).unwrap();
        generate_beacon(b"test_seed", 2, &mut out2).unwrap();
        assert_ne!(out1, out2);
    }

    #[test]
    fn test_beacon_without_seed() {
        let mut out1 = [0u8; 32];
        let mut out2 = [0u8; 32];
        generate_beacon(&[], 0, &mut out1).unwrap();
        generate_beacon(&[], 0, &mut out2).unwrap();
        // Without seed, uses OS entropy — outputs should differ
        assert_ne!(out1, out2);
    }
}
