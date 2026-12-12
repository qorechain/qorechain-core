package pqc

import (
	"github.com/qorechain/qorechain-core/x/pqc/ffi"
)

// LibraryCheck runs the start-up checks of libqorepqc (source fingerprint,
// then the known-answer self-test) without creating the keeper:
// `qorechaind check-libs`.
func LibraryCheck() (path, version, loaded, expected, commit string, err error) {
	err = ffi.CheckSourceFingerprint()
	if err == nil {
		err = ffi.StartupSelfTest()
	}
	return ffi.LibraryPath(), ffi.NewFFIClient().Version(), ffi.SourceDigest(), ffi.ExpectedSourceDigest, ffi.SourceCommit(), err
}
