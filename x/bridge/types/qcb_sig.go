package types

import (
	"crypto/ed25519"
	"math/big"

	"github.com/cloudflare/circl/sign/slhdsa"
	"github.com/ethereum/go-ethereum/crypto"
)

// Classical and post-quantum committee signature checks (QCB-WIRE-SPEC 3.4).

// secp256k1HalfN is n/2 for the low-s rule (EIP-2).
var secp256k1HalfN, _ = new(big.Int).SetString("7fffffffffffffffffffffffffffffff5d576e7357a4501ddfe92f46681b20a0", 16)

// VerifyQCBSecp256k1 checks a 65-byte r||s||v signature over digest (no
// prefix) against a 20-byte Ethereum address. v is 27 or 28 and s is low.
func VerifyQCBSecp256k1(digest [32]byte, sig []byte, addr []byte) bool {
	if len(sig) != 65 || len(addr) != 20 {
		return false
	}
	v := sig[64]
	if v != 27 && v != 28 {
		return false
	}
	s := new(big.Int).SetBytes(sig[32:64])
	r := new(big.Int).SetBytes(sig[0:32])
	if s.Sign() == 0 || r.Sign() == 0 || s.Cmp(secp256k1HalfN) > 0 {
		return false
	}
	rs := make([]byte, 65)
	copy(rs, sig[:64])
	rs[64] = v - 27
	pub, err := crypto.SigToPub(digest[:], rs)
	if err != nil {
		return false
	}
	got := crypto.PubkeyToAddress(*pub)
	for i := range got {
		if got[i] != addr[i] {
			return false
		}
	}
	return true
}

// VerifyQCBEd25519 checks a 64-byte ed25519 signature over the 32 digest bytes.
func VerifyQCBEd25519(digest [32]byte, sig []byte, pub []byte) bool {
	if len(sig) != ed25519.SignatureSize || len(pub) != ed25519.PublicKeySize {
		return false
	}
	return ed25519.Verify(ed25519.PublicKey(pub), digest[:], sig)
}

// VerifyQCBSLHDSA checks an SLH-DSA-SHA2-128s signature (FIPS 205, pure,
// empty context) over the 32 digest bytes.
func VerifyQCBSLHDSA(digest [32]byte, sig []byte, pub []byte) bool {
	if len(sig) != SLHDSASignatureSize || len(pub) != SLHDSAPublicKeySize {
		return false
	}
	pk := slhdsa.PublicKey{ID: slhdsa.SHA2_128s}
	if err := pk.UnmarshalBinary(pub); err != nil {
		return false
	}
	return slhdsa.Verify(&pk, slhdsa.NewMessage(digest[:]), sig, nil)
}
