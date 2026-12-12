package ffi

import "sync/atomic"

// PQCProvider is an abstraction layer over PQC cryptographic operations.
// It enables swapping the underlying implementation (e.g., from the native
// FFI bridge to Go stdlib crypto/mlkem when it reaches production readiness)
// without changing callers.
type PQCProvider interface {
	// Sign produces a digital signature over msg using the given private key.
	Sign(privkey, msg []byte) ([]byte, error)

	// Verify checks that sig is a valid signature over msg for the given public key.
	Verify(pubkey, msg, sig []byte) (bool, error)

	// KEMEncapsulate performs key encapsulation using the recipient's public key,
	// returning the ciphertext and a shared secret.
	KEMEncapsulate(pubkey []byte) (ciphertext, sharedSecret []byte, err error)

	// KEMDecapsulate recovers the shared secret from a ciphertext using the
	// recipient's private key.
	KEMDecapsulate(privkey, ciphertext []byte) ([]byte, error)

	// KeyGen generates a fresh keypair for the default signature algorithm.
	KeyGen() (pubkey, privkey []byte, err error)
}

// FFIPQCProvider implements PQCProvider by delegating to the existing C FFI
// functions exposed via the FFIClient. It uses Dilithium-5 for signing and
// ML-KEM-1024 for key encapsulation — matching the chain's default algorithms.
type FFIPQCProvider struct {
	client *FFIClient
}

// NewFFIPQCProvider creates a new FFI-backed PQC provider.
func NewFFIPQCProvider() *FFIPQCProvider {
	return &FFIPQCProvider{client: NewFFIClient()}
}

// Sign creates a Dilithium-5 signature.
func (p *FFIPQCProvider) Sign(privkey, msg []byte) ([]byte, error) {
	return p.client.DilithiumSign(privkey, msg)
}

// Verify checks a Dilithium-5 signature.
func (p *FFIPQCProvider) Verify(pubkey, msg, sig []byte) (bool, error) {
	return p.client.DilithiumVerify(pubkey, msg, sig)
}

// KEMEncapsulate performs ML-KEM-1024 encapsulation.
func (p *FFIPQCProvider) KEMEncapsulate(pubkey []byte) ([]byte, []byte, error) {
	return p.client.MLKEMEncapsulate(pubkey)
}

// KEMDecapsulate performs ML-KEM-1024 decapsulation.
func (p *FFIPQCProvider) KEMDecapsulate(privkey, ciphertext []byte) ([]byte, error) {
	return p.client.MLKEMDecapsulate(privkey, ciphertext)
}

// KeyGen generates a Dilithium-5 keypair.
func (p *FFIPQCProvider) KeyGen() ([]byte, []byte, error) {
	return p.client.DilithiumKeygen()
}

// DefaultProvider returns the FFI-based PQC provider, which is the production
// default backed by the Rust libqorepqc library.
func DefaultProvider() PQCProvider {
	return NewFFIPQCProvider()
}

// activeProvider is the package-level PQC provider instance.
// Callers should use GetProvider() and SetProvider() to access or swap it.
var activeProvider atomic.Pointer[PQCProvider]

func init() {
	p := PQCProvider(DefaultProvider())
	activeProvider.Store(&p)
}

// GetProvider returns the currently active PQC provider.
func GetProvider() PQCProvider {
	return *activeProvider.Load()
}

// SetProvider replaces the active PQC provider. This is intended for testing
// or for future migration to alternative implementations (e.g., Go stdlib
// crypto/mlkem, hardware security modules, or remote signing services).
func SetProvider(p PQCProvider) {
	if p == nil {
		return
	}
	activeProvider.Store(&p)
}
