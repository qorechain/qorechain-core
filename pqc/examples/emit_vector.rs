// Emits a (publicKey, message, signature) triple produced by the chain's PQC
// scheme, hex-encoded, so an independent ML-DSA-87 implementation can verify it.
use qorepqc::dilithium::Dilithium5;
use qorepqc::traits::PQCSignatureScheme;

fn hex(b: &[u8]) -> String {
    let mut s = String::with_capacity(b.len() * 2);
    for x in b { s.push_str(&format!("{:02x}", x)); }
    s
}

fn main() {
    let scheme = Dilithium5;
    let (pk, sk) = scheme.keygen().unwrap();
    let msg = b"qorechain-pqc-standards-interop-proof".to_vec();
    let sig = scheme.sign(&sk, &msg).unwrap();
    assert!(scheme.verify(&pk, &msg, &sig).unwrap(), "self-verify must pass");
    println!("{}", hex(&pk));
    println!("{}", hex(&msg));
    println!("{}", hex(&sig));
}
