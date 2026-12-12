package types

import (
	"strings"
	"testing"
)

// v0Tx: payer (signer), signer2 (read-only signer), program; the
// instruction names the payer, signer2 and lookup keys 3, 4 (one writable,
// one read-only from one table).
func v0Tx(t *testing.T, extraStatic ...[32]byte) *SolanaTransaction {
	t.Helper()
	a, b := solTestKey(11), solTestKey(12)
	prog := [32]byte{0x50}
	keys := [][32]byte{solPub(a), solPub(b)}
	keys = append(keys, extraStatic...)
	keys = append(keys, prog)
	pidx := uint8(len(keys) - 1)
	m := solTestMsg{
		header:    SolanaMessageHeader{2, 1, 1},
		keys:      keys,
		blockhash: [32]byte{1},
		v0:        true,
		ixs: []SolanaCompiledInstruction{{ProgramIDIndex: pidx,
			Accounts: []uint8{0, 1, pidx + 1, pidx + 2}, Data: []byte{1}}},
		lookups: []SolanaAddressTableLookup{{AccountKey: [32]byte{0x70}, WritableIndexes: []uint8{0}, ReadonlyIndexes: []uint8{1}}},
	}
	tx, err := ParseSolanaTransaction(signSolTestTx(m.encode(), a, b))
	if err != nil {
		t.Fatal(err)
	}
	return tx
}

func TestV0_ResolveLookupsNeverSigners(t *testing.T) {
	tx := v0Tx(t)
	w, r := [32]byte{0xA1}, [32]byte{0xA2}
	loaded := &SolanaLoadedAddresses{Writable: [][32]byte{w}, Readonly: [][32]byte{r}}
	for _, demotion := range []bool{false, true} {
		ixs, err := tx.ResolveInstructionsV0(loaded, demotion)
		if err != nil {
			t.Fatal(err)
		}
		m := ixs[0].Accounts
		if m[2].Address != w || !m[2].IsWritable || m[2].IsSigner {
			t.Fatalf("writable lookup %+v", m[2])
		}
		if m[3].Address != r || m[3].IsWritable || m[3].IsSigner {
			t.Fatalf("read-only lookup %+v", m[3])
		}
		if !m[0].IsSigner || !m[0].IsWritable || !m[1].IsSigner || m[1].IsWritable {
			t.Fatal("static signer flags changed")
		}
	}
	// The legacy resolver still refuses lookups.
	if _, err := tx.ResolveInstructions(); err == nil {
		t.Fatal("ResolveInstructions accepted lookups")
	}
	// Wrong number of loaded keys.
	if _, err := tx.ResolveInstructionsV0(&SolanaLoadedAddresses{Writable: [][32]byte{w}}, true); err == nil {
		t.Fatal("short load accepted")
	}
	if _, err := tx.ResolveInstructionsV0(nil, true); err == nil {
		t.Fatal("nil load accepted")
	}
}

// A lookup can never repeat a key: not a signer (which would otherwise be
// treated as signed by address), not a static key, not another loaded key,
// and not the account a window key was replaced by.
func TestV0_DuplicateKeysThroughLookupsRefused(t *testing.T) {
	tx := v0Tx(t, [32]byte{0x60})
	payer := tx.AccountKeys[0]
	cases := map[string]*SolanaLoadedAddresses{
		"signer as writable lookup":  {Writable: [][32]byte{payer}, Readonly: [][32]byte{{0xA2}}},
		"signer as read-only lookup": {Writable: [][32]byte{{0xA1}}, Readonly: [][32]byte{tx.AccountKeys[1]}},
		"static non-signer":          {Writable: [][32]byte{{0x60}}, Readonly: [][32]byte{{0xA2}}},
		"program id":                 {Writable: [][32]byte{{0x50}}, Readonly: [][32]byte{{0xA2}}},
		"two loaded keys the same":   {Writable: [][32]byte{{0xA1}}, Readonly: [][32]byte{{0xA1}}},
	}
	for name, l := range cases {
		if _, err := tx.ResolveInstructionsV0(l, true); err == nil || !strings.Contains(err.Error(), "repeats") {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// After a window substitution: the account the key now acts as is a
	// loaded key.
	acct := [32]byte{0xC0}
	if err := tx.SubstituteKey(payer, acct); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ResolveInstructionsV0(&SolanaLoadedAddresses{Writable: [][32]byte{acct}, Readonly: [][32]byte{{0xA2}}}, true); err == nil {
		t.Fatal("a lookup of the window account accepted")
	}
}

func TestV0_WritableDemotionRules(t *testing.T) {
	a := solTestKey(13)
	prog := [32]byte{0x50}
	m := solTestMsg{
		header: SolanaMessageHeader{1, 0, 0}, // every key writable by the header
		keys: [][32]byte{solPub(a), mustBase58Decode("SysvarC1ock11111111111111111111111111111111"),
			SystemProgramAddress, prog, {0x61}},
		blockhash: [32]byte{1},
		v0:        true,
		ixs:       []SolanaCompiledInstruction{{ProgramIDIndex: 3, Accounts: []uint8{0, 1, 2, 4, 5}, Data: []byte{1}}},
		lookups:   []SolanaAddressTableLookup{{AccountKey: [32]byte{0x70}, WritableIndexes: []uint8{0}}},
	}
	tx, err := ParseSolanaTransaction(signSolTestTx(m.encode(), a))
	if err != nil {
		t.Fatal(err)
	}
	rentSysvar := mustBase58Decode("SysvarRent111111111111111111111111111111111")
	loaded := &SolanaLoadedAddresses{Writable: [][32]byte{rentSysvar}}
	keys := tx.AllAccountKeys(loaded)
	type want struct{ old, solana bool }
	exp := []want{
		{true, true},   // fee payer
		{true, false},  // Clock sysvar: reserved
		{true, false},  // System program: reserved
		{false, false}, // invoked program
		{true, true},   // plain account
		{true, false},  // Rent sysvar loaded writable: reserved
	}
	for i, x := range exp {
		if got := tx.IsWritableV0(keys, loaded, i, false); got != x.old {
			t.Fatalf("key %d without demotion: %v", i, got)
		}
		if got := tx.IsWritableV0(keys, loaded, i, true); got != x.solana {
			t.Fatalf("key %d with demotion: %v", i, got)
		}
	}
	// With the upgradeable loader among the keys an invoked program id is
	// not demoted (Solana's exception for deploys and upgrades).
	m.keys[4] = BPFLoaderAddress
	tx, err = ParseSolanaTransaction(signSolTestTx(m.encode(), a))
	if err != nil {
		t.Fatal(err)
	}
	keys = tx.AllAccountKeys(loaded)
	if !tx.IsWritableV0(keys, loaded, 3, true) || tx.IsWritableV0(keys, loaded, 3, false) {
		t.Fatal("upgradeable loader exception")
	}
	if tx.IsWritableV0(keys, loaded, 4, true) {
		t.Fatal("the loader itself is reserved")
	}
	for _, k := range [][32]byte{SystemProgramAddress, ComputeBudgetProgramAddress, AddressLookupTableProgramAddress, BPFLoaderAddress} {
		if !IsReservedAccountKey(k) {
			t.Fatalf("%s not reserved", Base58Encode(k))
		}
	}
	if IsReservedAccountKey(SPLTokenAddress) {
		t.Fatal("SPL Token is not a reserved key on Solana")
	}
}

func TestComputeBudget_HeapFrames(t *testing.T) {
	// Without the switch only the default frame is accepted.
	if _, err := cbTransferTx(t, cbHeap(64*1024)).ComputeBudget(); err == nil {
		t.Fatal("64 KiB accepted without the heap switch")
	}
	cb, err := cbTransferTx(t).ComputeBudgetWith(true)
	if err != nil || cb.HeapBytes != 32*1024 {
		t.Fatalf("default heap %d %v", cb.HeapBytes, err)
	}
	for _, h := range []uint32{32 * 1024, 33 * 1024, 64 * 1024, 256 * 1024} {
		cb, err := cbTransferTx(t, cbHeap(h)).ComputeBudgetWith(true)
		if err != nil || cb.HeapBytes != h {
			t.Fatalf("%d: %d %v", h, cb.HeapBytes, err)
		}
	}
	for _, h := range []uint32{0, 31 * 1024, 32*1024 + 1, 64*1024 + 512, 257 * 1024} {
		if _, err := cbTransferTx(t, cbHeap(h)).ComputeBudgetWith(true); err == nil {
			t.Fatalf("heap %d accepted", h)
		}
	}
	// Twice is refused.
	if _, err := cbTransferTx(t, cbHeap(64*1024), cbHeap(64*1024)).ComputeBudgetWith(true); err == nil {
		t.Fatal("two heap frames accepted")
	}
	// Agave's heap cost: 8 units per 32 KiB page beyond the first.
	for h, c := range map[uint32]uint64{32 * 1024: 0, 33 * 1024: 8, 64 * 1024: 8, 65 * 1024: 16, 256 * 1024: 56} {
		if SolanaHeapCost(h) != c {
			t.Fatalf("cost of %d: %d", h, SolanaHeapCost(h))
		}
	}
	// The runtime field: 0 for the default, KiB otherwise.
	if RuntimeHeapFrameField(32*1024) != 0 || RuntimeHeapFrameField(256*1024) != 256<<RuntimeHeapFrameShift ||
		RuntimeHeapFrameField(257*1024) != 0 || RuntimeHeapFrameField(256*1024)&^RuntimeHeapFrameMask != 0 {
		t.Fatal("heap field")
	}
	if AllRuntimeFlags&RuntimeHeapFrameMask != RuntimeHeapFrameMask {
		t.Fatal("the heap field is not in the flags the library must know")
	}
}
