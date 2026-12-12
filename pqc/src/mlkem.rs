use fips203::ml_kem_1024;
use fips203::traits::{Decaps, Encaps, KeyGen, SerDes};
use zeroize::Zeroizing;

use crate::error::PQCError;
use crate::traits::{PQCKEMScheme, ALGORITHM_MLKEM1024};

/// NIST FIPS 203 ML-KEM-1024 — security level 5.
///
/// Key encapsulation mechanism for post-quantum key exchange, used in hybrid
/// mode alongside classical ECDH for defense-in-depth. Backed by the `fips203`
/// crate (the same standards implementation used by the public qorechain-pqc
/// library), so ciphertexts and shared secrets are byte-compatible with FIPS-203.
pub struct MLKEM1024;

/// ML-KEM-1024 sizes (FIPS-203).
pub const MLKEM1024_PUBKEY_SIZE: usize = 1568;
pub const MLKEM1024_PRIVKEY_SIZE: usize = 3168;
pub const MLKEM1024_CIPHERTEXT_SIZE: usize = 1568;
pub const MLKEM1024_SHARED_SECRET_SIZE: usize = 32;

impl PQCKEMScheme for MLKEM1024 {
    fn keygen(&self) -> Result<(Vec<u8>, Vec<u8>), PQCError> {
        let (ek, dk) = ml_kem_1024::KG::try_keygen().map_err(|_| PQCError::KeygenFailed)?;
        Ok((ek.into_bytes().to_vec(), dk.into_bytes().to_vec()))
    }

    fn encapsulate(&self, pubkey: &[u8]) -> Result<(Vec<u8>, Vec<u8>), PQCError> {
        if pubkey.len() != MLKEM1024_PUBKEY_SIZE {
            return Err(PQCError::InvalidKeyLength);
        }
        let ek_arr: [u8; MLKEM1024_PUBKEY_SIZE] = pubkey
            .try_into()
            .map_err(|_| PQCError::InvalidKeyLength)?;
        let ek = ml_kem_1024::EncapsKey::try_from_bytes(ek_arr)
            .map_err(|_| PQCError::InvalidKeyLength)?;
        let (ss, ct) = ek.try_encaps().map_err(|_| PQCError::EncapsulateFailed)?;
        Ok((ct.into_bytes().to_vec(), ss.into_bytes().to_vec()))
    }

    fn decapsulate(&self, privkey: &[u8], ciphertext: &[u8]) -> Result<Vec<u8>, PQCError> {
        if privkey.len() != MLKEM1024_PRIVKEY_SIZE {
            return Err(PQCError::InvalidKeyLength);
        }
        if ciphertext.len() != MLKEM1024_CIPHERTEXT_SIZE {
            return Err(PQCError::InvalidCiphertextLength);
        }
        let sk_bytes = Zeroizing::new(privkey.to_vec());
        let dk_arr: [u8; MLKEM1024_PRIVKEY_SIZE] = sk_bytes
            .as_slice()
            .try_into()
            .map_err(|_| PQCError::InvalidKeyLength)?;
        let dk = ml_kem_1024::DecapsKey::try_from_bytes(dk_arr)
            .map_err(|_| PQCError::InvalidKeyLength)?;
        let ct_arr: [u8; MLKEM1024_CIPHERTEXT_SIZE] = ciphertext
            .try_into()
            .map_err(|_| PQCError::InvalidCiphertextLength)?;
        let ct = ml_kem_1024::CipherText::try_from_bytes(ct_arr)
            .map_err(|_| PQCError::InvalidCiphertextLength)?;
        let ss = dk.try_decaps(&ct).map_err(|_| PQCError::DecapsulateFailed)?;
        // Note: the returned Vec<u8> for the shared secret is unprotected — the caller
        // (Go FFI bridge) is responsible for zeroing it after use via zeroBytes().
        Ok(ss.into_bytes().to_vec())
    }

    fn algorithm_id(&self) -> u32 {
        ALGORITHM_MLKEM1024
    }

    fn public_key_size(&self) -> usize {
        MLKEM1024_PUBKEY_SIZE
    }

    fn private_key_size(&self) -> usize {
        MLKEM1024_PRIVKEY_SIZE
    }

    fn ciphertext_size(&self) -> usize {
        MLKEM1024_CIPHERTEXT_SIZE
    }

    fn shared_secret_size(&self) -> usize {
        MLKEM1024_SHARED_SECRET_SIZE
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_mlkem1024_keygen() {
        let scheme = MLKEM1024;
        let (pk, sk) = scheme.keygen().unwrap();
        assert_eq!(pk.len(), MLKEM1024_PUBKEY_SIZE);
        assert_eq!(sk.len(), MLKEM1024_PRIVKEY_SIZE);
    }

    #[test]
    fn test_mlkem1024_encap_decap() {
        let scheme = MLKEM1024;
        let (pk, sk) = scheme.keygen().unwrap();
        let (ct, ss_enc) = scheme.encapsulate(&pk).unwrap();
        assert_eq!(ct.len(), MLKEM1024_CIPHERTEXT_SIZE);
        assert_eq!(ss_enc.len(), MLKEM1024_SHARED_SECRET_SIZE);
        let ss_dec = scheme.decapsulate(&sk, &ct).unwrap();
        assert_eq!(ss_enc, ss_dec);
    }

    #[test]
    fn test_mlkem1024_wrong_key() {
        let scheme = MLKEM1024;
        let (pk, _) = scheme.keygen().unwrap();
        let (_, sk2) = scheme.keygen().unwrap();
        let (ct, ss_enc) = scheme.encapsulate(&pk).unwrap();
        let ss_dec = scheme.decapsulate(&sk2, &ct).unwrap();
        // With wrong key, shared secrets should differ (implicit rejection).
        assert_ne!(ss_enc, ss_dec);
    }

    #[test]
    fn test_mlkem1024_invalid_key_length() {
        let scheme = MLKEM1024;
        assert!(matches!(scheme.encapsulate(&[0u8; 10]), Err(PQCError::InvalidKeyLength)));
        assert!(matches!(
            scheme.decapsulate(&[0u8; 10], &[0u8; MLKEM1024_CIPHERTEXT_SIZE]),
            Err(PQCError::InvalidKeyLength)
        ));
    }

    #[test]
    fn test_mlkem1024_algorithm_id() {
        let scheme = MLKEM1024;
        assert_eq!(scheme.algorithm_id(), ALGORITHM_MLKEM1024);
        assert_eq!(scheme.algorithm_id(), 2);
    }
}
