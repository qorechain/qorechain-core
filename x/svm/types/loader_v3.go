package types

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"

	"filippo.io/edwards25519"
)

// BPF Upgradeable Loader v3 (v3.2.9, svm-upgradeable-loader): the account
// layouts and instruction encodings of Solana's
// BPFLoaderUpgradeab1e11111111111111111111111, byte for byte as Agave
// (bincode: enum tags are u32 little endian, Option<Pubkey> is one byte 0/1
// followed by the key when present). The program itself runs in the keeper.

// LoaderV3ProgramID is the loader's id (the same address that owns program
// bytecode since v3.2.8, BPFLoaderAddress).
var LoaderV3ProgramID = BPFLoaderAddress

// UpgradeableLoaderState tags.
const (
	LoaderStateUninitialized uint32 = 0
	LoaderStateBuffer        uint32 = 1
	LoaderStateProgram       uint32 = 2
	LoaderStateProgramData   uint32 = 3
)

// Fixed sizes of the states (Agave UpgradeableLoaderState::size_of_*).
const (
	LoaderUninitializedSize       = 4
	LoaderBufferMetadataSize      = 37 // tag + Option<Pubkey>
	LoaderProgramSize             = 36 // tag + Pubkey
	LoaderProgramDataMetadataSize = 45 // tag + slot + Option<Pubkey>
	// LoaderDefaultComputeUnits is what one loader instruction consumes
	// (Agave's UPGRADEABLE_LOADER_COMPUTE_UNITS).
	LoaderDefaultComputeUnits uint64 = 2_370
	// LoaderMaxPermittedDataLength is Solana's account size bound (10 MiB).
	LoaderMaxPermittedDataLength uint64 = 10 * 1024 * 1024
)

// UpgradeableLoaderInstruction tags.
const (
	LoaderIxInitializeBuffer     uint32 = 0
	LoaderIxWrite                uint32 = 1
	LoaderIxDeployWithMaxDataLen uint32 = 2
	LoaderIxUpgrade              uint32 = 3
	LoaderIxSetAuthority         uint32 = 4
	LoaderIxClose                uint32 = 5
	LoaderIxExtendProgram        uint32 = 6
	LoaderIxSetAuthorityChecked  uint32 = 7
	LoaderIxMigrate              uint32 = 8
	LoaderIxExtendProgramChecked uint32 = 9
)

// LoaderState is a decoded UpgradeableLoaderState.
type LoaderState struct {
	Tag uint32
	// HasAuthority / Authority: Buffer.authority_address and
	// ProgramData.upgrade_authority_address.
	HasAuthority bool
	Authority    [32]byte
	// ProgramData is Program.programdata_address.
	ProgramData [32]byte
	// Slot is ProgramData.slot.
	Slot uint64
}

// DecodeLoaderState reads the state at the start of an account's data. It
// refuses anything that is not exactly one of Solana's states: an unknown
// tag (the raw ELF of a v3.2.8 bytecode account starts 0x7F 'E' 'L' 'F'), an
// Option byte other than 0 or 1, or data too short for the state.
func DecodeLoaderState(data []byte) (LoaderState, error) {
	if len(data) < 4 {
		return LoaderState{}, fmt.Errorf("loader state: %d bytes", len(data))
	}
	s := LoaderState{Tag: binary.LittleEndian.Uint32(data)}
	readOpt := func(at int) error {
		if len(data) < at+1 {
			return fmt.Errorf("loader state: truncated")
		}
		switch data[at] {
		case 0:
			return nil
		case 1:
			if len(data) < at+33 {
				return fmt.Errorf("loader state: truncated authority")
			}
			s.HasAuthority = true
			copy(s.Authority[:], data[at+1:at+33])
			return nil
		default:
			return fmt.Errorf("loader state: invalid option byte %d", data[at])
		}
	}
	switch s.Tag {
	case LoaderStateUninitialized:
		return s, nil
	case LoaderStateBuffer:
		if len(data) < LoaderBufferMetadataSize {
			return LoaderState{}, fmt.Errorf("loader state: buffer shorter than its metadata")
		}
		return s, readOpt(4)
	case LoaderStateProgram:
		if len(data) < LoaderProgramSize {
			return LoaderState{}, fmt.Errorf("loader state: program shorter than its state")
		}
		copy(s.ProgramData[:], data[4:36])
		return s, nil
	case LoaderStateProgramData:
		if len(data) < LoaderProgramDataMetadataSize {
			return LoaderState{}, fmt.Errorf("loader state: programdata shorter than its metadata")
		}
		s.Slot = binary.LittleEndian.Uint64(data[4:12])
		return s, readOpt(12)
	default:
		return LoaderState{}, fmt.Errorf("loader state: unknown tag %d", s.Tag)
	}
}

// putOpt writes an Option<Pubkey> at dst (33 bytes reserved; None writes 0 and
// clears the key bytes, so the layout is deterministic).
func putOpt(dst []byte, has bool, key [32]byte) {
	if has {
		dst[0] = 1
		copy(dst[1:33], key[:])
		return
	}
	for i := 0; i < 33; i++ {
		dst[i] = 0
	}
}

// PutLoaderBufferState writes Buffer{authority} into the first 37 bytes of data.
func PutLoaderBufferState(data []byte, has bool, authority [32]byte) {
	binary.LittleEndian.PutUint32(data[0:4], LoaderStateBuffer)
	putOpt(data[4:37], has, authority)
}

// LoaderProgramState is the 36 bytes of Program{programdata}.
func LoaderProgramState(programData [32]byte) []byte {
	out := make([]byte, LoaderProgramSize)
	binary.LittleEndian.PutUint32(out[0:4], LoaderStateProgram)
	copy(out[4:], programData[:])
	return out
}

// PutLoaderProgramDataState writes ProgramData{slot, authority} into the first
// 45 bytes of data.
func PutLoaderProgramDataState(data []byte, slot uint64, has bool, authority [32]byte) {
	binary.LittleEndian.PutUint32(data[0:4], LoaderStateProgramData)
	binary.LittleEndian.PutUint64(data[4:12], slot)
	putOpt(data[12:45], has, authority)
}

// LoaderInstruction is a decoded UpgradeableLoaderInstruction.
type LoaderInstruction struct {
	Tag             uint32
	Offset          uint32 // Write
	Bytes           []byte // Write
	MaxDataLen      uint64 // DeployWithMaxDataLen
	AdditionalBytes uint32 // ExtendProgram(Checked)
}

// DecodeLoaderInstruction decodes instruction data exactly: trailing bytes,
// truncated fields and unknown tags are refused.
func DecodeLoaderInstruction(data []byte) (LoaderInstruction, error) {
	if len(data) < 4 {
		return LoaderInstruction{}, fmt.Errorf("loader instruction: %d bytes", len(data))
	}
	ix := LoaderInstruction{Tag: binary.LittleEndian.Uint32(data)}
	rest := data[4:]
	exact := func(n int) error {
		if len(rest) != n {
			return fmt.Errorf("loader instruction %d: %d data bytes, want %d", ix.Tag, len(rest), n)
		}
		return nil
	}
	switch ix.Tag {
	case LoaderIxInitializeBuffer, LoaderIxUpgrade, LoaderIxSetAuthority, LoaderIxClose,
		LoaderIxSetAuthorityChecked, LoaderIxMigrate:
		return ix, exact(0)
	case LoaderIxWrite:
		if len(rest) < 12 {
			return LoaderInstruction{}, fmt.Errorf("loader write: truncated")
		}
		ix.Offset = binary.LittleEndian.Uint32(rest[0:4])
		n := binary.LittleEndian.Uint64(rest[4:12])
		if n != uint64(len(rest)-12) {
			return LoaderInstruction{}, fmt.Errorf("loader write: length %d, %d bytes follow", n, len(rest)-12)
		}
		ix.Bytes = rest[12:]
		return ix, nil
	case LoaderIxDeployWithMaxDataLen:
		if err := exact(8); err != nil {
			return LoaderInstruction{}, err
		}
		ix.MaxDataLen = binary.LittleEndian.Uint64(rest)
		return ix, nil
	case LoaderIxExtendProgram, LoaderIxExtendProgramChecked:
		if err := exact(4); err != nil {
			return LoaderInstruction{}, err
		}
		ix.AdditionalBytes = binary.LittleEndian.Uint32(rest)
		return ix, nil
	default:
		return LoaderInstruction{}, fmt.Errorf("loader instruction: unknown tag %d", ix.Tag)
	}
}

// IsOnCurve reports whether 32 bytes decode to an ed25519 point, as
// curve25519-dalek's CompressedEdwardsY::decompress decides it (a PDA is an
// address for which this is false).
func IsOnCurve(addr [32]byte) bool {
	_, err := new(edwards25519.Point).SetBytes(addr[:])
	return err == nil
}

// CreateProgramAddress is Solana's create_program_address: sha256 of the
// seeds, the program id and "ProgramDerivedAddress", refused when on the curve.
func CreateProgramAddress(seeds [][]byte, program [32]byte) ([32]byte, bool) {
	if len(seeds) > 16 {
		return [32]byte{}, false
	}
	h := sha256.New()
	for _, s := range seeds {
		if len(s) > 32 {
			return [32]byte{}, false
		}
		h.Write(s)
	}
	h.Write(program[:])
	h.Write([]byte("ProgramDerivedAddress"))
	var out [32]byte
	copy(out[:], h.Sum(nil))
	if IsOnCurve(out) {
		return [32]byte{}, false
	}
	return out, true
}

// FindProgramAddress is Solana's find_program_address (bump 255 down to 0).
func FindProgramAddress(seeds [][]byte, program [32]byte) ([32]byte, uint8, bool) {
	for b := 255; b >= 0; b-- {
		s := append(append([][]byte{}, seeds...), []byte{byte(b)})
		if a, ok := CreateProgramAddress(s, program); ok {
			return a, uint8(b), true
		}
	}
	return [32]byte{}, 0, false
}

// LoaderProgramDataAddress is the ProgramData account of a program: the PDA
// of the loader with the program id as its only seed.
func LoaderProgramDataAddress(program [32]byte) [32]byte {
	a, _, _ := FindProgramAddress([][]byte{program[:]}, LoaderV3ProgramID)
	return a
}
