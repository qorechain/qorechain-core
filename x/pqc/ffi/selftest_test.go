package ffi

import (
	"strings"
	"testing"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

func TestStartupSelfTestPassesWithShippedLibrary(t *testing.T) {
	if err := StartupSelfTest(); err != nil {
		t.Fatalf("self-test failed against the library in lib/: %v", err)
	}
	if p := LibraryPath(); !strings.Contains(p, "libqorepqc") {
		t.Fatalf("LibraryPath() = %q, want the loaded libqorepqc", p)
	}
}

// brokenClient wraps the real client and breaks one property at a time, the
// way a stale or substituted library would.
type brokenClient struct {
	*FFIClient
	rejectKAT    bool
	acceptAll    bool
	nonStdSig    bool
	badKEM       bool
	legacyReject bool
}

func (b brokenClient) Verify(id types.AlgorithmID, pk, msg, sig []byte) (bool, error) {
	if b.acceptAll {
		return true, nil
	}
	if b.rejectKAT {
		return false, nil
	}
	return b.FFIClient.Verify(id, pk, msg, sig)
}

func (b brokenClient) DilithiumVerify(pk, msg, sig []byte) (bool, error) {
	if b.legacyReject {
		return false, nil
	}
	return b.FFIClient.DilithiumVerify(pk, msg, sig)
}

func (b brokenClient) DilithiumSign(sk, msg []byte) ([]byte, error) {
	s, err := b.FFIClient.DilithiumSign(sk, msg)
	if b.nonStdSig && err == nil {
		s[0] ^= 0xff
	}
	return s, err
}

func (b brokenClient) MLKEMDecapsulate(sk, ct []byte) ([]byte, error) {
	ss, err := b.FFIClient.MLKEMDecapsulate(sk, ct)
	if b.badKEM && err == nil {
		ss[0] ^= 0xff
	}
	return ss, err
}

// TestSelfTestCatchesBrokenLibraries checks each way a wrong
// library could behave makes the self-test fail.
func TestSelfTestCatchesBrokenLibraries(t *testing.T) {
	real := NewFFIClient()
	if err := SelfTest(brokenClient{FFIClient: real}); err != nil {
		t.Fatalf("pass-through wrapper failed: %v", err)
	}
	for name, c := range map[string]brokenClient{
		"pre-FIPS verify (rejects the vector)": {FFIClient: real, rejectKAT: true},
		"accepts anything":                     {FFIClient: real, acceptAll: true},
		"legacy path rejects the vector":       {FFIClient: real, legacyReject: true},
		"non-standard signatures":              {FFIClient: real, nonStdSig: true},
		"broken ML-KEM":                        {FFIClient: real, badKEM: true},
	} {
		if err := SelfTest(c); err == nil {
			t.Errorf("%s: self-test passed", name)
		}
	}
}
