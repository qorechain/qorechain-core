package types

import (
	"encoding/binary"
	"errors"
)

// Compact binary encoding of a stored SVM account (v3.2.9,
// svm-account-binary-encoding).
//
// Before it every account was stored as encoding/json of SVMAccount: the data
// as base64 (4/3 of its size) plus field names and two 32-byte arrays written
// as decimal number lists (about 100 to 130 bytes each), all paid at the store's
// per-byte write and read gas. With the switch NEW writes use this layout;
// readers accept both, so accounts written before the switch read as before
// and nothing has to be migrated. A JSON value always starts with '{' (0x7B),
// so the version byte below can never be the first byte of an old record.
//
//	byte 0      AccountBinaryV1 (0xB1)
//	bytes 1-32  address
//	8 bytes     lamports, little endian
//	8 bytes     data_len, little endian
//	32 bytes    owner
//	1 byte      flags: bit 0 executable, bit 1 chunked (an upgradeable
//	            loader Buffer stored in chunks, svm-upgradeable-loader);
//	            every other bit must be zero (reserved for fields added
//	            later; a new SVMAccount field MUST get a bit here, which
//	            TestAccountBinaryCoversEveryField enforces)
//	8 bytes     rent_epoch, little endian
//	the data    exactly len(Data) bytes, to the end of the value
//
// Decoding is strict (exact length, unknown flag bits refused), so one account has one
// encoding and every node reads the same value. Data decodes to a non-nil
// slice, as JSON decodes the "" it writes for an empty one; no code path
// distinguishes nil from empty data (bytes.Equal, len).
const AccountBinaryV1 byte = 0xB1

const accountBinaryHeader = 1 + 32 + 8 + 8 + 32 + 1 + 8

// Flag bits of the binary layout.
const (
	accountFlagExecutable byte = 1 << 0
	accountFlagChunked    byte = 1 << 1
	accountFlagsKnown          = accountFlagExecutable | accountFlagChunked
)

// AccountBinaryFields is the number of SVMAccount fields the binary layout
// encodes. A branch that adds a field to SVMAccount must encode it (a flag
// bit or a new layout version) and raise this, or stored records would lose
// it silently; TestAccountBinaryCoversEveryField fails until it does.
const AccountBinaryFields = 8

// ErrAccountEncoding is returned for a malformed binary account record.
var ErrAccountEncoding = errors.New("malformed binary SVM account record")

// EncodeAccountBinary is the svm-account-binary-encoding layout of a.
func EncodeAccountBinary(a *SVMAccount) []byte {
	out := make([]byte, accountBinaryHeader, accountBinaryHeader+len(a.Data))
	out[0] = AccountBinaryV1
	copy(out[1:33], a.Address[:])
	binary.LittleEndian.PutUint64(out[33:41], a.Lamports)
	binary.LittleEndian.PutUint64(out[41:49], a.DataLen)
	copy(out[49:81], a.Owner[:])
	if a.Executable {
		out[81] |= accountFlagExecutable
	}
	if a.Chunked {
		out[81] |= accountFlagChunked
	}
	binary.LittleEndian.PutUint64(out[82:90], a.RentEpoch)
	return append(out, a.Data...)
}

// IsAccountBinary reports whether a stored value is in the binary layout.
func IsAccountBinary(bz []byte) bool { return len(bz) > 0 && bz[0] == AccountBinaryV1 }

// DecodeAccountBinary is the inverse of EncodeAccountBinary.
func DecodeAccountBinary(bz []byte) (SVMAccount, error) {
	var a SVMAccount
	if len(bz) < accountBinaryHeader || bz[0] != AccountBinaryV1 {
		return a, ErrAccountEncoding
	}
	copy(a.Address[:], bz[1:33])
	a.Lamports = binary.LittleEndian.Uint64(bz[33:41])
	a.DataLen = binary.LittleEndian.Uint64(bz[41:49])
	copy(a.Owner[:], bz[49:81])
	if bz[81]&^accountFlagsKnown != 0 {
		return a, ErrAccountEncoding
	}
	a.Executable = bz[81]&accountFlagExecutable != 0
	a.Chunked = bz[81]&accountFlagChunked != 0
	a.RentEpoch = binary.LittleEndian.Uint64(bz[82:90])
	a.Data = append(make([]byte, 0, len(bz)-accountBinaryHeader), bz[accountBinaryHeader:]...)
	return a, nil
}
