package types

import (
	"encoding/binary"
	"errors"
	"fmt"

	errorsmod "cosmossdk.io/errors"
)

// Address lookup tables (v3.2.9, svm-address-lookup-tables and
// svm-solana-v0-lookups).
//
// This is a direct reading of Agave's address-lookup-table program and of
// the lookup resolution of a v0 message. Everything here is pure and
// deterministic; the keeper supplies the current slot and the accounts.
//
// Slots: on QoreChain every block is one SVM slot and no slot is skipped.
// Both rules that depend on Solana's SlotHashes sysvar take it from the ONE
// list the keeper builds (Keeper.SlotHashes / SlotHashesPosition, at most 512
// entries; the runtime's program reads the same list): StatusIn / LookupIn
// take its position function. Once 512 hashes are kept it is exactly the
// slots current-512 .. current-1 (what Status / Lookup assume):
//   - CreateLookupTable takes a recent_slot in that window (the table address
//     is derived from it);
//   - a deactivated table stays usable until its deactivation slot leaves the
//     window, and can be closed only then. A closed table's address can
//     therefore never be derived again (its recent_slot is older still), so
//     a cached view of a table can never come back with other contents.

// AddressLookupTableProgramAddress is AddressLookupTab1e1111111111111111111111111.
var AddressLookupTableProgramAddress = mustBase58Decode("AddressLookupTab1e1111111111111111111111111")

const (
	// LookupTableMetaSize is Agave's LOOKUP_TABLE_META_SIZE: the serialised
	// ProgramState::LookupTable(meta) padded to 56 bytes.
	LookupTableMetaSize = 56
	// LookupTableMaxAddresses is LOOKUP_TABLE_MAX_ADDRESSES.
	LookupTableMaxAddresses = 256
	// SolanaSlotHashesEntries is SlotHashes' MAX_ENTRIES.
	SolanaSlotHashesEntries uint64 = 512
	// LookupTableComputeUnits is the program's DEFAULT_COMPUTE_UNITS.
	LookupTableComputeUnits uint64 = 750
	// lookupTableActive is Slot::MAX, the deactivation slot of an active table.
	lookupTableActive = ^uint64(0)
)

// Registered errors of the lookup table program and of v0 lookups. Codes 60
// and up are this item's, clear of the other v3.2.9 SVM work.
var (
	// ErrLookupTableInstruction is a refused lookup table program
	// instruction (bad data, wrong state, wrong authority, not yet closable).
	ErrLookupTableInstruction = errorsmod.Register(ModuleName, 60, "address lookup table instruction refused")
	// ErrLookupTableUnusable is a v0 lookup that cannot be resolved (no such
	// table, not a table, deactivated, index not active).
	ErrLookupTableUnusable = errorsmod.Register(ModuleName, 61, "address lookup table lookup refused")
)

// ErrLookupTable is wrapped by every lookup table failure.
var ErrLookupTable = errors.New("address lookup table")

func altErr(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrLookupTable, fmt.Sprintf(format, a...))
}

// LookupTableMeta is Agave's LookupTableMeta.
type LookupTableMeta struct {
	DeactivationSlot           uint64
	LastExtendedSlot           uint64
	LastExtendedSlotStartIndex uint8
	// Authority is nil for a frozen table.
	Authority *[32]byte
}

// LookupTable is a decoded lookup table account.
type LookupTable struct {
	Meta      LookupTableMeta
	Addresses [][32]byte
}

// NewLookupTableMeta is the meta CreateLookupTable writes.
func NewLookupTableMeta(authority [32]byte) LookupTableMeta {
	a := authority
	return LookupTableMeta{DeactivationSlot: lookupTableActive, Authority: &a}
}

// IsDeactivating reports whether the table was deactivated (it may still be
// usable during the cooldown).
func (m LookupTableMeta) IsDeactivating() bool { return m.DeactivationSlot != lookupTableActive }

// LookupTableStatus is Agave's LookupTableStatus.
type LookupTableStatus int

const (
	LookupTableActivated LookupTableStatus = iota
	LookupTableDeactivating
	LookupTableDeactivated
)

// SlotHashesPositionFunc is the position of a slot in SlotHashes (0 =
// newest), false if it is not there (Keeper.SlotHashesPosition).
type SlotHashesPositionFunc func(slot uint64) (int, bool)

// FullSlotHashes is SlotHashes holding every slot current-512 .. current-1
// (the steady state once 512 hashes are kept).
func FullSlotHashes(current uint64) SlotHashesPositionFunc {
	return func(slot uint64) (int, bool) {
		if slot < current && current-slot <= SolanaSlotHashesEntries {
			return int(current - 1 - slot), true
		}
		return 0, false
	}
}

// StatusIn is Agave's LookupTableMeta::status against the SlotHashes whose
// positions pos gives. remaining is the number of slots until a deactivating
// table is deactivated.
func (m LookupTableMeta) StatusIn(current uint64, pos SlotHashesPositionFunc) (status LookupTableStatus, remaining uint64) {
	d := m.DeactivationSlot
	if d == lookupTableActive {
		return LookupTableActivated, 0
	}
	if d >= current {
		// The deactivation slot is the current slot (or, impossibly, a later
		// one): Solana reports MAX_ENTRIES + 1 slots to go.
		return LookupTableDeactivating, SolanaSlotHashesEntries + 1
	}
	if p, ok := pos(d); ok {
		if uint64(p) >= SolanaSlotHashesEntries {
			return LookupTableDeactivating, 0
		}
		return LookupTableDeactivating, SolanaSlotHashesEntries - uint64(p)
	}
	return LookupTableDeactivated, 0
}

// Status is StatusIn with a full SlotHashes (current-512 .. current-1).
func (m LookupTableMeta) Status(current uint64) (status LookupTableStatus, remaining uint64) {
	return m.StatusIn(current, FullSlotHashes(current))
}

// IsRecentSlot reports whether slot is in a full SlotHashes at current: one
// of the 512 slots before it. (The runtime's program asks the real list.)
func IsRecentSlot(slot, current uint64) bool {
	_, ok := FullSlotHashes(current)(slot)
	return ok
}

// DecodeLookupTable is Agave's AddressLookupTable::deserialize. The meta is
// bincode (u32 enum tag, u64, u64, u8, Option<Pubkey>, u16 padding); the
// addresses follow from byte 56 and must be whole keys.
func DecodeLookupTable(data []byte) (*LookupTable, error) {
	if len(data) < LookupTableMetaSize {
		return nil, altErr("account data of %d bytes is shorter than the table meta", len(data))
	}
	switch tag := binary.LittleEndian.Uint32(data[0:4]); tag {
	case 1:
	case 0:
		return nil, altErr("the table is not initialized")
	default:
		return nil, altErr("invalid table state %d", tag)
	}
	var t LookupTable
	t.Meta.DeactivationSlot = binary.LittleEndian.Uint64(data[4:12])
	t.Meta.LastExtendedSlot = binary.LittleEndian.Uint64(data[12:20])
	t.Meta.LastExtendedSlotStartIndex = data[20]
	// The u16 padding after the authority is not checked, as in bincode.
	switch data[21] {
	case 0:
	case 1:
		var a [32]byte
		copy(a[:], data[22:54])
		t.Meta.Authority = &a
	default:
		return nil, altErr("invalid authority tag %d", data[21])
	}
	raw := data[LookupTableMetaSize:]
	if len(raw)%32 != 0 {
		return nil, altErr("table address data of %d bytes is not a whole number of keys", len(raw))
	}
	n := len(raw) / 32
	t.Addresses = make([][32]byte, n)
	for i := 0; i < n; i++ {
		copy(t.Addresses[i][:], raw[i*32:])
	}
	return &t, nil
}

// EncodeMeta writes the meta into the first 56 bytes of data, zeroed first
// (Agave's overwrite_meta_data).
func (m LookupTableMeta) EncodeMeta(data []byte) {
	md := data[:LookupTableMetaSize]
	for i := range md {
		md[i] = 0
	}
	binary.LittleEndian.PutUint32(md[0:4], 1)
	binary.LittleEndian.PutUint64(md[4:12], m.DeactivationSlot)
	binary.LittleEndian.PutUint64(md[12:20], m.LastExtendedSlot)
	md[20] = m.LastExtendedSlotStartIndex
	if m.Authority != nil {
		md[21] = 1
		copy(md[22:54], m.Authority[:])
	}
}

// Encode is the whole account data of the table.
func (t *LookupTable) Encode() []byte {
	out := make([]byte, LookupTableMetaSize+32*len(t.Addresses))
	t.Meta.EncodeMeta(out)
	for i, a := range t.Addresses {
		copy(out[LookupTableMetaSize+32*i:], a[:])
	}
	return out
}

// ActiveAddressesLen is Agave's get_active_addresses_len: a deactivated table
// cannot be used, and addresses appended in the current slot are not usable
// until the next one.
func (t *LookupTable) ActiveAddressesLen(current uint64) (int, error) {
	return t.ActiveAddressesLenIn(current, FullSlotHashes(current))
}

// ActiveAddressesLenIn is ActiveAddressesLen against the SlotHashes whose
// positions pos gives.
func (t *LookupTable) ActiveAddressesLenIn(current uint64, pos SlotHashesPositionFunc) (int, error) {
	if st, _ := t.Meta.StatusIn(current, pos); st == LookupTableDeactivated {
		return 0, altErr("the table is deactivated")
	}
	if current > t.Meta.LastExtendedSlot {
		return len(t.Addresses), nil
	}
	n := int(t.Meta.LastExtendedSlotStartIndex)
	if n > len(t.Addresses) {
		n = len(t.Addresses)
	}
	return n, nil
}

// Lookup returns the addresses at idx, all below the active length.
func (t *LookupTable) Lookup(current uint64, idx []uint8) ([][32]byte, error) {
	return t.LookupIn(current, FullSlotHashes(current), idx)
}

// LookupIn is Lookup against the SlotHashes whose positions pos gives (the
// keeper passes Keeper.SlotHashesPosition).
func (t *LookupTable) LookupIn(current uint64, pos SlotHashesPositionFunc, idx []uint8) ([][32]byte, error) {
	active, err := t.ActiveAddressesLenIn(current, pos)
	if err != nil {
		return nil, err
	}
	out := make([][32]byte, len(idx))
	for i, x := range idx {
		if int(x) >= active {
			return nil, altErr("lookup index %d is not below the table's %d active addresses", x, active)
		}
		out[i] = t.Addresses[x]
	}
	return out, nil
}

// Lookup table program instructions (bincode: u32 tag, then the fields).
const (
	ALTCreateLookupTable     uint32 = 0
	ALTFreezeLookupTable     uint32 = 1
	ALTExtendLookupTable     uint32 = 2
	ALTDeactivateLookupTable uint32 = 3
	ALTCloseLookupTable      uint32 = 4
)

// ALTInstruction is a decoded lookup table program instruction.
type ALTInstruction struct {
	Kind         uint32
	RecentSlot   uint64     // Create
	BumpSeed     uint8      // Create
	NewAddresses [][32]byte // Extend
}

// DecodeALTInstruction decodes instruction data as Agave's
// limited_deserialize does (fixed-width integers, trailing bytes allowed).
func DecodeALTInstruction(d []byte) (ALTInstruction, error) {
	var ix ALTInstruction
	if len(d) < 4 {
		return ix, altErr("invalid instruction data")
	}
	ix.Kind = binary.LittleEndian.Uint32(d[0:4])
	d = d[4:]
	switch ix.Kind {
	case ALTCreateLookupTable:
		if len(d) < 9 {
			return ix, altErr("invalid instruction data")
		}
		ix.RecentSlot = binary.LittleEndian.Uint64(d[0:8])
		ix.BumpSeed = d[8]
	case ALTExtendLookupTable:
		if len(d) < 8 {
			return ix, altErr("invalid instruction data")
		}
		n := binary.LittleEndian.Uint64(d[0:8])
		d = d[8:]
		// The instruction fits a packet, so a longer list cannot be real.
		if n > uint64(len(d)/32) {
			return ix, altErr("invalid instruction data")
		}
		ix.NewAddresses = make([][32]byte, n)
		for i := uint64(0); i < n; i++ {
			copy(ix.NewAddresses[i][:], d[32*i:])
		}
	case ALTFreezeLookupTable, ALTDeactivateLookupTable, ALTCloseLookupTable:
	default:
		return ix, altErr("invalid instruction data")
	}
	return ix, nil
}

// EncodeALTInstruction is the instruction data for ix (clients and tests).
func EncodeALTInstruction(ix ALTInstruction) []byte {
	out := binary.LittleEndian.AppendUint32(nil, ix.Kind)
	switch ix.Kind {
	case ALTCreateLookupTable:
		out = binary.LittleEndian.AppendUint64(out, ix.RecentSlot)
		out = append(out, ix.BumpSeed)
	case ALTExtendLookupTable:
		out = binary.LittleEndian.AppendUint64(out, uint64(len(ix.NewAddresses)))
		for _, a := range ix.NewAddresses {
			out = append(out, a[:]...)
		}
	}
	return out
}

// CreateProgramAddress (Solana's create_program_address) is shared with the
// upgradeable loader (loader_v3.go).

// LookupTableAddress is the address CreateLookupTable derives for authority,
// recentSlot and bump.
func LookupTableAddress(authority [32]byte, recentSlot uint64, bump uint8) ([32]byte, bool) {
	return CreateProgramAddress([][]byte{
		authority[:], binary.LittleEndian.AppendUint64(nil, recentSlot), {bump},
	}, AddressLookupTableProgramAddress)
}

// FindLookupTableAddress is find_program_address for a lookup table (clients
// and tests): the highest bump that gives an off-curve address.
func FindLookupTableAddress(authority [32]byte, recentSlot uint64) ([32]byte, uint8) {
	for b := 255; b >= 0; b-- {
		if a, ok := LookupTableAddress(authority, recentSlot, uint8(b)); ok {
			return a, uint8(b)
		}
	}
	return [32]byte{}, 0
}

// LookupTableCreatedBy reports the table a top-level CreateLookupTable
// instruction creates: the address the program derives from the authority
// (account 1), the recent slot and the bump, when account 0 is that address.
// The keeper counts it as signed by the program (its own PDA), as the
// runtime attests a table created through an invocation.
func LookupTableCreatedBy(data []byte, accounts []AccountMeta) ([32]byte, bool) {
	ix, err := DecodeALTInstruction(data)
	if err != nil || ix.Kind != ALTCreateLookupTable || len(accounts) < 2 {
		return [32]byte{}, false
	}
	a, ok := LookupTableAddress(accounts[1].Address, ix.RecentSlot, ix.BumpSeed)
	if !ok || a != accounts[0].Address {
		return [32]byte{}, false
	}
	return a, true
}
