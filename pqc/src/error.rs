/// PQC error codes returned through the FFI boundary.
/// Negative values indicate errors; 0 = success; 1 = verified (for verify ops).
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
#[repr(i32)]
pub enum PQCError {
    Success = 0,
    InvalidAlgorithm = -1,
    KeygenFailed = -2,
    SignFailed = -3,
    VerifyFailed = -4,
    InvalidKeyLength = -5,
    InvalidSignatureLength = -6,
    InvalidCiphertextLength = -7,
    EncapsulateFailed = -8,
    DecapsulateFailed = -9,
    BufferTooSmall = -10,
    NullPointer = -11,
    InternalError = -99,
}

impl PQCError {
    pub fn code(self) -> i32 {
        self as i32
    }
}

impl std::fmt::Display for PQCError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            Self::Success => write!(f, "success"),
            Self::InvalidAlgorithm => write!(f, "invalid or unsupported algorithm ID"),
            Self::KeygenFailed => write!(f, "key generation failed"),
            Self::SignFailed => write!(f, "signing failed"),
            Self::VerifyFailed => write!(f, "verification failed"),
            Self::InvalidKeyLength => write!(f, "invalid key length"),
            Self::InvalidSignatureLength => write!(f, "invalid signature length"),
            Self::InvalidCiphertextLength => write!(f, "invalid ciphertext length"),
            Self::EncapsulateFailed => write!(f, "encapsulation failed"),
            Self::DecapsulateFailed => write!(f, "decapsulation failed"),
            Self::BufferTooSmall => write!(f, "output buffer too small"),
            Self::NullPointer => write!(f, "null pointer argument"),
            Self::InternalError => write!(f, "internal error"),
        }
    }
}

impl std::error::Error for PQCError {}
