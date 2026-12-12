package wasmfilter

import (
	errorsmod "cosmossdk.io/errors"
)

// CheckLightClientCode applies the upload checks of x/wasm's message server
// (checkUpload, all of its switches on) to code bound for another wasm VM,
// the 08-wasm light client's: the module must unpack, in one gzip member,
// to exactly its declared size and at most maxSize bytes (the light client
// VM's own limit, not wasmd's); the bytecode check must accept it; it may
// carry no float operator, must be within the module shape bounds, at most
// MaxUploadCustomBytes of custom sections, MaxUploadFunctions functions and
// MaxUploadCompiledSize of conservative compiled size. The error wraps
// ErrCodeRefused.
//
// It charges no gas: its callers are governance-only paths, it runs only
// after the signer was found to be the authority, and the work is bounded by
// maxSize (one unpack and one inspection pass).
func CheckLightClientCode(code []byte, maxSize uint64) error {
	declared, ok := DeclaredUploadSize(code)
	if !ok || declared > maxSize {
		return errorsmod.Wrapf(ErrCodeRefused, "%v: declared size over %d bytes", ErrUploadSize, maxSize)
	}
	raw, err := unpackUploadBounded(code, declared)
	if err != nil || uint64(len(raw)) != declared {
		return errorsmod.Wrapf(ErrCodeRefused, "%v: declared %d bytes", ErrUploadSize, declared)
	}
	st, err := Inspect(raw)
	if err != nil {
		return errorsmod.Wrapf(ErrCodeRefused, "%v", err)
	}
	if st.FloatOps > 0 {
		return errorsmod.Wrapf(ErrCodeRefused, "%v: %d float operators", ErrFloatOpcode, st.FloatOps)
	}
	if err := CheckShape(st); err != nil {
		return errorsmod.Wrapf(ErrCodeRefused, "%v", err)
	}
	if st.CustomBytes > MaxUploadCustomBytes {
		return errorsmod.Wrapf(ErrCodeRefused, "%v: %d bytes, at most %d", ErrCustomSections, st.CustomBytes, MaxUploadCustomBytes)
	}
	if st.Functions > MaxUploadFunctions {
		return errorsmod.Wrapf(ErrCodeRefused, "%v: %d, at most %d", ErrTooManyFunctions, st.Functions, MaxUploadFunctions)
	}
	if c := ConservativeCompiledSize(len(raw), st); c > MaxUploadCompiledSize {
		return errorsmod.Wrapf(ErrCodeRefused, "%v: about %d bytes, at most %d", ErrCompiledTooLarge, c, MaxUploadCompiledSize)
	}
	return nil
}
