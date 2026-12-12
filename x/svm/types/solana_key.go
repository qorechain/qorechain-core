package types

import (
	"bytes"

	"filippo.io/edwards25519"
)

// IsSolanaSignerKey reports whether addr is an ed25519 public key that a
// private key can control, under the strict rules Solana's signature check
// (verify_strict) applies:
//
//   - it is the canonical encoding of a point on the curve. A PDA is off the
//     curve by construction, so no PDA is ever a signer key;
//   - the point is not of small order. For a small-order key anyone can forge
//     a signature that the plain RFC 8032 check (crypto/ed25519.Verify)
//     accepts, so such a "key" would let anybody act as that address.
//
// It is the single definition the chain uses for "an address someone can sign
// for with an ed25519 key": the Solana transaction signer check, the SVM
// window key check and the v3.2.9 rule that lets lamports reach such an
// address all call it, so value is only sent where a signer can exist.
func IsSolanaSignerKey(addr [32]byte) bool {
	p, err := new(edwards25519.Point).SetBytes(addr[:])
	if err != nil {
		return false
	}
	// SetBytes also accepts non-canonical encodings (y >= p); refuse them so
	// one key has one address.
	if !bytes.Equal(p.Bytes(), addr[:]) {
		return false
	}
	// [8]P is the identity exactly when P is in the small-order subgroup.
	return new(edwards25519.Point).MultByCofactor(p).Equal(edwards25519.NewIdentityPoint()) != 1
}
