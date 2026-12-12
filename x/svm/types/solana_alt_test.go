package types

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"strings"
	"testing"
)

func altKey(b byte) (k [32]byte) {
	for i := range k {
		k[i] = b
	}
	return k
}

// Agave's layout: a 56-byte meta, then the keys.
func TestLookupTable_EncodeDecodeLayout(t *testing.T) {
	auth := altKey(7)
	tb := &LookupTable{Meta: NewLookupTableMeta(auth), Addresses: [][32]byte{altKey(1), altKey(2)}}
	tb.Meta.LastExtendedSlot = 0x0102
	tb.Meta.LastExtendedSlotStartIndex = 1
	d := tb.Encode()
	if len(d) != 56+64 {
		t.Fatalf("len %d", len(d))
	}
	if binary.LittleEndian.Uint32(d[0:4]) != 1 || binary.LittleEndian.Uint64(d[4:12]) != ^uint64(0) ||
		binary.LittleEndian.Uint64(d[12:20]) != 0x0102 || d[20] != 1 || d[21] != 1 ||
		!bytes.Equal(d[22:54], auth[:]) || d[54] != 0 || d[55] != 0 {
		t.Fatalf("meta bytes %x", d[:56])
	}
	got, err := DecodeLookupTable(d)
	if err != nil || len(got.Addresses) != 2 || got.Addresses[1] != altKey(2) || *got.Meta.Authority != auth {
		t.Fatalf("decode %v %+v", err, got)
	}
	// Frozen: tag 0 and the authority bytes zeroed.
	got.Meta.Authority = nil
	d2 := got.Encode()
	if d2[21] != 0 || !bytes.Equal(d2[22:54], make([]byte, 32)) {
		t.Fatal("a frozen table keeps authority bytes")
	}
	if g, _ := DecodeLookupTable(d2); g.Meta.Authority != nil {
		t.Fatal("frozen table decodes with an authority")
	}
	// Refusals: uninitialized, bad tag, bad option tag, short, partial key.
	bad := [][]byte{
		make([]byte, 56),
		append([]byte{2, 0, 0, 0}, d[4:]...),
		append(append(append([]byte{}, d[:21]...), 2), d[22:]...),
		d[:55],
		append(append([]byte{}, d...), 1),
	}
	for i, b := range bad {
		if _, err := DecodeLookupTable(b); err == nil {
			t.Fatalf("bad table %d decoded", i)
		}
	}
}

// Activation and deactivation, with SlotHashes = the 512 previous slots.
func TestLookupTable_StatusAndCooldown(t *testing.T) {
	m := NewLookupTableMeta(altKey(1))
	if st, _ := m.Status(1000); st != LookupTableActivated {
		t.Fatal("new table not active")
	}
	m.DeactivationSlot = 1000
	if st, rem := m.Status(1000); st != LookupTableDeactivating || rem != 513 {
		t.Fatalf("same slot: %v %d", st, rem)
	}
	if st, rem := m.Status(1001); st != LookupTableDeactivating || rem != 512 {
		t.Fatalf("next slot: %v %d", st, rem)
	}
	if st, rem := m.Status(1512); st != LookupTableDeactivating || rem != 1 {
		t.Fatalf("last cooldown slot: %v %d", st, rem)
	}
	if st, _ := m.Status(1513); st != LookupTableDeactivated {
		t.Fatal("cooldown not over at d+513")
	}
	tb := &LookupTable{Meta: m, Addresses: [][32]byte{altKey(1)}}
	if _, err := tb.ActiveAddressesLen(1512); err != nil {
		t.Fatal("a deactivating table must stay usable")
	}
	if _, err := tb.ActiveAddressesLen(1513); err == nil {
		t.Fatal("a deactivated table must not be usable")
	}
	if !IsRecentSlot(999, 1000) || !IsRecentSlot(488, 1000) || IsRecentSlot(487, 1000) || IsRecentSlot(1000, 1000) {
		t.Fatal("recent slot window")
	}
}

// Addresses appended in the current slot are not usable until the next.
func TestLookupTable_ActiveLengthAndIndexes(t *testing.T) {
	tb := &LookupTable{Meta: NewLookupTableMeta(altKey(9)), Addresses: [][32]byte{altKey(1), altKey(2), altKey(3)}}
	tb.Meta.LastExtendedSlot = 50
	tb.Meta.LastExtendedSlotStartIndex = 1
	if n, _ := tb.ActiveAddressesLen(50); n != 1 {
		t.Fatalf("same slot active %d", n)
	}
	if n, _ := tb.ActiveAddressesLen(51); n != 3 {
		t.Fatalf("next slot active %d", n)
	}
	if _, err := tb.Lookup(50, []uint8{1}); err == nil {
		t.Fatal("an address added this slot was usable")
	}
	got, err := tb.Lookup(51, []uint8{2, 0})
	if err != nil || got[0] != altKey(3) || got[1] != altKey(1) {
		t.Fatalf("lookup %v %v", got, err)
	}
	if _, err := tb.Lookup(51, []uint8{3}); err == nil {
		t.Fatal("index past the table")
	}
}

func TestALTInstruction_Codec(t *testing.T) {
	for _, ix := range []ALTInstruction{
		{Kind: ALTCreateLookupTable, RecentSlot: 77, BumpSeed: 254},
		{Kind: ALTFreezeLookupTable},
		{Kind: ALTExtendLookupTable, NewAddresses: [][32]byte{altKey(4), altKey(5)}},
		{Kind: ALTDeactivateLookupTable},
		{Kind: ALTCloseLookupTable},
	} {
		got, err := DecodeALTInstruction(EncodeALTInstruction(ix))
		if err != nil || got.Kind != ix.Kind || got.RecentSlot != ix.RecentSlot || got.BumpSeed != ix.BumpSeed ||
			len(got.NewAddresses) != len(ix.NewAddresses) {
			t.Fatalf("%+v -> %+v %v", ix, got, err)
		}
	}
	// Agave's create data: tag 0, u64 slot, u8 bump.
	if d := EncodeALTInstruction(ALTInstruction{Kind: 0, RecentSlot: 1, BumpSeed: 2}); !bytes.Equal(d, []byte{0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 2}) {
		t.Fatalf("create data %x", d)
	}
	for _, d := range [][]byte{nil, {0, 0, 0}, {9, 0, 0, 0}, {0, 0, 0, 0, 1}, {2, 0, 0, 0, 5, 0, 0, 0, 0, 0, 0, 0}} {
		if _, err := DecodeALTInstruction(d); err == nil {
			t.Fatalf("decoded %x", d)
		}
	}
}

// The derivation is Solana's create_program_address with the documented
// seed order; the address is off the curve and differs per slot and key.
func TestLookupTableAddress_Derivation(t *testing.T) {
	auth := altKey(3)
	a, bump := FindLookupTableAddress(auth, 100)
	h := sha256.New()
	h.Write(auth[:])
	h.Write(binary.LittleEndian.AppendUint64(nil, 100))
	h.Write([]byte{bump})
	h.Write(AddressLookupTableProgramAddress[:])
	h.Write([]byte("ProgramDerivedAddress"))
	if !bytes.Equal(h.Sum(nil), a[:]) {
		t.Fatal("derivation differs from create_program_address")
	}
	if IsSolanaSignerKey(a) {
		t.Fatal("a table address is a signer key")
	}
	if b, _ := FindLookupTableAddress(auth, 101); b == a {
		t.Fatal("another slot, same address")
	}
	if b, _ := FindLookupTableAddress(altKey(4), 100); b == a {
		t.Fatal("another authority, same address")
	}
	if _, ok := CreateProgramAddress([][]byte{bytes.Repeat([]byte{1}, 33)}, auth); ok {
		t.Fatal("seed longer than 32 accepted")
	}
	if !strings.HasPrefix(Base58Encode(AddressLookupTableProgramAddress), "AddressLookupTab1e") {
		t.Fatal("program id")
	}
}

// The status follows the SlotHashes it is given : during the ramp after the v3.2.9 height the list is
// shorter than 512, and a deactivated table leaves it (and becomes closable,
// its lookups refused) as soon as its deactivation slot does, as Agave's
// program decides from its sysvar cache. With a full list it equals Status.
func TestLookupTableStatusFollowsSlotHashes(t *testing.T) {
	short := func(current uint64) SlotHashesPositionFunc { // 150 entries
		return func(slot uint64) (int, bool) {
			if slot < current && current-slot <= 150 {
				return int(current - 1 - slot), true
			}
			return 0, false
		}
	}
	m := NewLookupTableMeta([32]byte{1})
	m.DeactivationSlot = 1000
	for cur := uint64(1000); cur <= 1600; cur++ {
		st, rem := m.StatusIn(cur, FullSlotHashes(cur))
		if st2, rem2 := m.Status(cur); st != st2 || rem != rem2 {
			t.Fatalf("slot %d: StatusIn(full) %v/%d != Status %v/%d", cur, st, rem, st2, rem2)
		}
		st, _ = m.StatusIn(cur, short(cur))
		want := LookupTableDeactivating
		if cur > 1150 {
			want = LookupTableDeactivated
		}
		if st != want {
			t.Fatalf("slot %d with 150 hashes: %v, want %v", cur, st, want)
		}
	}
	tbl := &LookupTable{Meta: m, Addresses: [][32]byte{{7}}}
	tbl.Meta.LastExtendedSlot = 10
	if _, err := tbl.LookupIn(1151, short(1151), []uint8{0}); err == nil {
		t.Fatal("lookup through a table whose deactivation slot left SlotHashes accepted")
	}
	if _, err := tbl.LookupIn(1151, FullSlotHashes(1151), []uint8{0}); err != nil {
		t.Fatalf("lookup with a full list (still cooling down): %v", err)
	}
}
