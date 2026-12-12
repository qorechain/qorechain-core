package types

import "testing"

// svm-solana-duplicate-accounts: only the SAME key index may repeat inside
// one instruction; every other sanitize rule, and the uniqueness of the keys,
// are unchanged, and the strict parser still refuses the repeat.
func TestSolanaTx_DuplicateInstructionAccounts(t *testing.T) {
	payer := solTestKey(1)
	m, _ := transferTx(payer, [32]byte{0xAA}, 1)
	m.ixs[0].Accounts = []uint8{0, 0} // System transfer to oneself
	raw := signSolTestTx(m.encode(), payer)
	if _, err := ParseSolanaTransaction(raw); err == nil {
		t.Fatal("strict parser accepted a repeated index")
	}
	tx, err := ParseSolanaTransactionDup(raw)
	if err != nil {
		t.Fatal(err)
	}
	ixs, err := tx.ResolveInstructions()
	if err != nil {
		t.Fatal(err)
	}
	a := ixs[0].Accounts
	if len(a) != 2 || a[0] != a[1] || !a[0].IsSigner || !a[0].IsWritable {
		t.Fatalf("both positions must carry the key's own flags: %+v", a)
	}
	// A read-only unsigned key repeated stays read-only and unsigned.
	m2, _ := transferTx(payer, [32]byte{0xAA}, 1)
	m2.ixs[0].Accounts = []uint8{0, 1, 2, 2}
	tx2, err := ParseSolanaTransactionDup(signSolTestTx(m2.encode(), payer))
	if err != nil {
		t.Fatal(err)
	}
	ixs2, _ := tx2.ResolveInstructions()
	if p := ixs2[0].Accounts[3]; p.IsSigner || p.IsWritable {
		t.Fatalf("a repeat gained a flag: %+v", p)
	}
	// Still refused by the permissive parser: duplicate static keys (one
	// address under two indices), out of range, program index 0.
	for name, mut := range map[string]func(m *solTestMsg){
		"duplicate key":     func(m *solTestMsg) { m.keys[1] = m.keys[0]; m.ixs[0].Accounts = []uint8{0, 1} },
		"account index oob": func(m *solTestMsg) { m.ixs[0].Accounts = []uint8{0, 0, 7} },
		"program index 0":   func(m *solTestMsg) { m.ixs[0].ProgramIDIndex = 0 },
	} {
		c, _ := transferTx(payer, [32]byte{0xAA}, 1)
		c.keys = append([][32]byte(nil), c.keys...)
		c.ixs = []SolanaCompiledInstruction{{ProgramIDIndex: 2, Accounts: []uint8{0, 1}, Data: c.ixs[0].Data}}
		mut(&c)
		if _, err := ParseSolanaTransactionDup(signSolTestTx(c.encode(), payer)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// Two different key indices naming one address (possible only through a
// lookup table) are refused at resolution, so a looked-up copy of a signer
// key can never stand next to it in an instruction.
func TestSolanaTx_ResolveRefusesTwoIndicesOneKey(t *testing.T) {
	payer := solTestKey(1)
	m, _ := transferTx(payer, [32]byte{0xAA}, 1)
	tx, err := ParseSolanaTransactionDup(signSolTestTx(m.encode(), payer))
	if err != nil {
		t.Fatal(err)
	}
	keys := append(append([][32]byte(nil), tx.AccountKeys...), tx.AccountKeys[0]) // index 3 = a "loaded" copy of the payer
	tx.Instructions[0].Accounts = []uint8{0, 3}
	if _, err := tx.resolve(keys, func(int) bool { return true }); err == nil {
		t.Fatal("two indices of one key accepted")
	}
	tx.Instructions[0].Accounts = []uint8{0, 0}
	if _, err := tx.resolve(keys, func(int) bool { return true }); err != nil {
		t.Fatal(err)
	}
}

func TestUniqueAccountMetas(t *testing.T) {
	a, b := [32]byte{1}, [32]byte{2}
	u, pos, differ := UniqueAccountMetas([]AccountMeta{{Address: a, IsSigner: true, IsWritable: true}, {Address: b}, {Address: a, IsSigner: true, IsWritable: true}})
	if len(u) != 2 || pos[0] != 0 || pos[1] != 1 || pos[2] != 0 || differ {
		t.Fatalf("%v %v %v", u, pos, differ)
	}
	u, _, differ = UniqueAccountMetas([]AccountMeta{{Address: a}, {Address: a, IsWritable: true}})
	if !differ || !u[0].IsWritable {
		t.Fatalf("flags: %+v %v", u, differ)
	}
	if HasRepeatedAccount([]AccountMeta{{Address: a}, {Address: b}}) || !HasRepeatedAccount([]AccountMeta{{Address: a}, {Address: b}, {Address: a}}) {
		t.Fatal("HasRepeatedAccount")
	}
}
