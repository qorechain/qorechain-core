use fips204::ml_dsa_87;
use fips204::traits::{SerDes, Signer, Verifier};
use zeroize::Zeroizing;

use crate::error::PQCError;
use crate::traits::{PQCSignatureScheme, ALGORITHM_DILITHIUM5};

/// NIST FIPS 204 ML-DSA-87 — security level 5.
///
/// Provides 256-bit classical / 128-bit quantum security. Backed by the
/// `fips204` crate (the same standards implementation used by the public
/// qorechain-pqc library), so signatures are byte-compatible with FIPS-204 and
/// verify under any standard ML-DSA-87 implementation (@noble, Bouncy Castle,
/// CIRCL, liboqs). Signatures use the empty context string (pure ML-DSA).
///
/// The `Dilithium5` type name is retained for source compatibility with the rest
/// of the framework; the algorithm is the final FIPS-204 ML-DSA-87 standard.
pub struct Dilithium5;

/// ML-DSA-87 sizes (FIPS-204; identical to the prior Dilithium-5 sizes).
pub const DILITHIUM5_PUBKEY_SIZE: usize = 2592;
pub const DILITHIUM5_PRIVKEY_SIZE: usize = 4896;
pub const DILITHIUM5_SIG_SIZE: usize = 4627;

impl PQCSignatureScheme for Dilithium5 {
    fn keygen(&self) -> Result<(Vec<u8>, Vec<u8>), PQCError> {
        let (pk, sk) = ml_dsa_87::try_keygen().map_err(|_| PQCError::KeygenFailed)?;
        // Note: the returned Vec<u8> for the private key is unprotected — the caller
        // (Go FFI bridge) is responsible for zeroing it after use via zeroBytes().
        Ok((pk.into_bytes().to_vec(), sk.into_bytes().to_vec()))
    }

    fn sign(&self, privkey: &[u8], message: &[u8]) -> Result<Vec<u8>, PQCError> {
        if privkey.len() != DILITHIUM5_PRIVKEY_SIZE {
            return Err(PQCError::InvalidKeyLength);
        }
        // Secret key material will be zeroized when `sk_bytes` goes out of scope.
        let sk_bytes = Zeroizing::new(privkey.to_vec());
        let sk_arr: [u8; DILITHIUM5_PRIVKEY_SIZE] = sk_bytes
            .as_slice()
            .try_into()
            .map_err(|_| PQCError::InvalidKeyLength)?;
        let sk = ml_dsa_87::PrivateKey::try_from_bytes(sk_arr)
            .map_err(|_| PQCError::InvalidKeyLength)?;
        // Empty context string (pure ML-DSA), hedged signing.
        let sig = sk.try_sign(message, &[]).map_err(|_| PQCError::SignFailed)?;
        Ok(sig.to_vec())
    }

    fn verify(&self, pubkey: &[u8], message: &[u8], signature: &[u8]) -> Result<bool, PQCError> {
        if pubkey.len() != DILITHIUM5_PUBKEY_SIZE {
            return Err(PQCError::InvalidKeyLength);
        }
        if signature.len() != DILITHIUM5_SIG_SIZE {
            return Err(PQCError::InvalidSignatureLength);
        }
        let pk_arr: [u8; DILITHIUM5_PUBKEY_SIZE] = pubkey
            .try_into()
            .map_err(|_| PQCError::InvalidKeyLength)?;
        let sig_arr: [u8; DILITHIUM5_SIG_SIZE] = signature
            .try_into()
            .map_err(|_| PQCError::InvalidSignatureLength)?;
        let pk = ml_dsa_87::PublicKey::try_from_bytes(pk_arr)
            .map_err(|_| PQCError::InvalidKeyLength)?;
        Ok(pk.verify(message, &sig_arr, &[]))
    }

    fn algorithm_id(&self) -> u32 {
        ALGORITHM_DILITHIUM5
    }

    fn public_key_size(&self) -> usize {
        DILITHIUM5_PUBKEY_SIZE
    }

    fn private_key_size(&self) -> usize {
        DILITHIUM5_PRIVKEY_SIZE
    }

    fn signature_size(&self) -> usize {
        DILITHIUM5_SIG_SIZE
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_dilithium5_keygen() {
        let scheme = Dilithium5;
        let (pk, sk) = scheme.keygen().unwrap();
        assert_eq!(pk.len(), DILITHIUM5_PUBKEY_SIZE);
        assert_eq!(sk.len(), DILITHIUM5_PRIVKEY_SIZE);
    }

    #[test]
    fn test_dilithium5_sign_verify() {
        let scheme = Dilithium5;
        let (pk, sk) = scheme.keygen().unwrap();
        let msg = b"QoreChain PQC test message";
        let sig = scheme.sign(&sk, msg).unwrap();
        assert_eq!(sig.len(), DILITHIUM5_SIG_SIZE);
        assert!(scheme.verify(&pk, msg, &sig).unwrap());
    }

    #[test]
    fn test_dilithium5_verify_wrong_message() {
        let scheme = Dilithium5;
        let (pk, sk) = scheme.keygen().unwrap();
        let sig = scheme.sign(&sk, b"original").unwrap();
        assert!(!scheme.verify(&pk, b"tampered", &sig).unwrap());
    }

    #[test]
    fn test_dilithium5_verify_wrong_key() {
        let scheme = Dilithium5;
        let (_, sk) = scheme.keygen().unwrap();
        let (pk2, _) = scheme.keygen().unwrap();
        let sig = scheme.sign(&sk, b"test").unwrap();
        assert!(!scheme.verify(&pk2, b"test", &sig).unwrap());
    }

    #[test]
    fn test_dilithium5_invalid_key_lengths() {
        let scheme = Dilithium5;
        assert!(matches!(scheme.sign(&[0u8; 10], b"msg"), Err(PQCError::InvalidKeyLength)));
        assert!(matches!(scheme.verify(&[0u8; 10], b"msg", &[0u8; DILITHIUM5_SIG_SIZE]), Err(PQCError::InvalidKeyLength)));
    }

    #[test]
    fn test_dilithium5_algorithm_id() {
        let scheme = Dilithium5;
        assert_eq!(scheme.algorithm_id(), ALGORITHM_DILITHIUM5);
        assert_eq!(scheme.algorithm_id(), 1);
    }
}
