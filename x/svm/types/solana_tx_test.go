package types

import (
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"testing"

	"filippo.io/edwards25519"
)

// solTestKey returns a deterministic ed25519 key for tests.
func solTestKey(seed byte) ed25519.PrivateKey {
	s := make([]byte, ed25519.SeedSize)
	for i := range s {
		s[i] = seed
	}
	return ed25519.NewKeyFromSeed(s)
}

func solPub(k ed25519.PrivateKey) (p [32]byte) {
	copy(p[:], k.Public().(ed25519.PublicKey))
	return p
}

// BuildSolanaTestTx encodes and signs a message the way Solana clients do.
// Exported to the package's tests only through this file.
type solTestMsg struct {
	header    SolanaMessageHeader
	keys      [][32]byte
	blockhash [32]byte
	ixs       []SolanaCompiledInstruction
	v0        bool
	lookups   []SolanaAddressTableLookup
}

func (m solTestMsg) encode() []byte {
	var b []byte
	if m.v0 {
		b = append(b, 0x80)
	}
	b = append(b, m.header.NumRequiredSignatures, m.header.NumReadonlySignedAccounts, m.header.NumReadonlyUnsignedAccounts)
	b = AppendShortvec(b, len(m.keys))
	for _, k := range m.keys {
		b = append(b, k[:]...)
	}
	b = append(b, m.blockhash[:]...)
	b = AppendShortvec(b, len(m.ixs))
	for _, ix := range m.ixs {
		b = append(b, ix.ProgramIDIndex)
		b = AppendShortvec(b, len(ix.Accounts))
		b = append(b, ix.Accounts...)
		b = AppendShortvec(b, len(ix.Data))
		b = append(b, ix.Data...)
	}
	if m.v0 {
		b = AppendShortvec(b, len(m.lookups))
		for _, l := range m.lookups {
			b = append(b, l.AccountKey[:]...)
			b = AppendShortvec(b, len(l.WritableIndexes))
			b = append(b, l.WritableIndexes...)
			b = AppendShortvec(b, len(l.ReadonlyIndexes))
			b = append(b, l.ReadonlyIndexes...)
		}
	}
	return b
}

func signSolTestTx(msg []byte, signers ...ed25519.PrivateKey) []byte {
	out := AppendShortvec(nil, len(signers))
	for _, s := range signers {
		out = append(out, ed25519.Sign(s, msg)...)
	}
	return append(out, msg...)
}

func systemTransferData(lamports uint64) []byte {
	d := binary.LittleEndian.AppendUint32(nil, 2)
	return binary.LittleEndian.AppendUint64(d, lamports)
}

// transferTx is the shape of `solana transfer`: payer (writable signer),
// recipient (writable), System program (read-only unsigned).
func transferTx(payer ed25519.PrivateKey, to [32]byte, lamports uint64) (solTestMsg, []byte) {
	m := solTestMsg{
		header:    SolanaMessageHeader{1, 0, 1},
		keys:      [][32]byte{solPub(payer), to, SystemProgramAddress},
		blockhash: [32]byte{9, 9, 9},
		ixs: []SolanaCompiledInstruction{{
			ProgramIDIndex: 2, Accounts: []uint8{0, 1}, Data: systemTransferData(lamports),
		}},
	}
	return m, signSolTestTx(m.encode(), payer)
}

func TestSolanaTx_ParseVerifyResolve(t *testing.T) {
	payer := solTestKey(1)
	to := [32]byte{0xAA, 1}
	_, raw := transferTx(payer, to, 1234)
	tx, err := ParseSolanaTransaction(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.VerifySignatures(); err != nil {
		t.Fatal(err)
	}
	if tx.FeePayer() != solPub(payer) || tx.Fee() != 5000 {
		t.Fatalf("fee payer/fee wrong: %x %d", tx.FeePayer(), tx.Fee())
	}
	ixs, err := tx.ResolveInstructions()
	if err != nil {
		t.Fatal(err)
	}
	if len(ixs) != 1 || ixs[0].ProgramID != SystemProgramAddress {
		t.Fatalf("instructions: %+v", ixs)
	}
	a := ixs[0].Accounts
	if !a[0].IsSigner || !a[0].IsWritable || a[1].IsSigner || !a[1].IsWritable {
		t.Fatalf("metas: %+v", a)
	}
	if tx.IsWritable(2) {
		t.Fatal("the System program key must be read-only")
	}
	if got := tx.SignatureBase58(); len(got) < 80 {
		t.Fatalf("signature base58 too short: %s", got)
	}
	back, err := Base58DecodeBytes(tx.SignatureBase58(), 64)
	if err != nil || string(back) != string(tx.Signatures[0][:]) {
		t.Fatalf("signature base58 round trip: %v", err)
	}
}

func TestSolanaTx_TamperedMessageFailsVerification(t *testing.T) {
	_, raw := transferTx(solTestKey(1), [32]byte{0xAA}, 1)
	raw[len(raw)-1] ^= 1 // last byte of the amount
	tx, err := ParseSolanaTransaction(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.VerifySignatures(); !errors.Is(err, ErrSolanaTx) {
		t.Fatalf("tampered message verified: %v", err)
	}
}

func TestSolanaTx_WrongSignerFailsVerification(t *testing.T) {
	m, _ := transferTx(solTestKey(1), [32]byte{0xAA}, 1)
	raw := signSolTestTx(m.encode(), solTestKey(2))
	tx, err := ParseSolanaTransaction(raw)
	if err != nil {
		t.Fatal(err)
	}
	if tx.VerifySignatures() == nil {
		t.Fatal("a signature by another key verified")
	}
}

func TestSolanaTx_SanitizeRefusals(t *testing.T) {
	payer := solTestKey(1)
	base, _ := transferTx(payer, [32]byte{0xAA}, 1)
	cases := map[string]func(m *solTestMsg){
		"fee payer read-only": func(m *solTestMsg) { m.header.NumReadonlySignedAccounts = 1 },
		"program index 0":     func(m *solTestMsg) { m.ixs[0].ProgramIDIndex = 0 },
		"program index oob":   func(m *solTestMsg) { m.ixs[0].ProgramIDIndex = 3 },
		"account index oob":   func(m *solTestMsg) { m.ixs[0].Accounts = []uint8{0, 7} },
		"duplicate key":       func(m *solTestMsg) { m.keys[1] = m.keys[0] },
		"index twice":         func(m *solTestMsg) { m.ixs[0].Accounts = []uint8{0, 0} },
		"header exceeds keys": func(m *solTestMsg) { m.header.NumReadonlyUnsignedAccounts = 3 },
	}
	for name, mut := range cases {
		m := base
		m.keys = append([][32]byte(nil), base.keys...)
		m.ixs = []SolanaCompiledInstruction{{
			ProgramIDIndex: base.ixs[0].ProgramIDIndex,
			Accounts:       append([]uint8(nil), base.ixs[0].Accounts...),
			Data:           base.ixs[0].Data,
		}}
		mut(&m)
		if _, err := ParseSolanaTransaction(signSolTestTx(m.encode(), payer)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Signature count must equal the header's required signers.
	m := base
	m.header.NumRequiredSignatures = 2
	if _, err := ParseSolanaTransaction(signSolTestTx(m.encode(), payer)); err == nil {
		t.Error("signature count mismatch accepted")
	}
}

func TestSolanaTx_TruncationAndTrailingBytes(t *testing.T) {
	_, raw := transferTx(solTestKey(1), [32]byte{0xAA}, 1)
	for n := 0; n < len(raw); n++ {
		if _, err := ParseSolanaTransaction(raw[:n]); err == nil {
			t.Fatalf("truncated to %d bytes accepted", n)
		}
	}
	if _, err := ParseSolanaTransaction(append(append([]byte(nil), raw...), 0)); err == nil {
		t.Fatal("trailing byte accepted")
	}
	big := make([]byte, SolanaPacketDataSize+1)
	if _, err := ParseSolanaTransaction(big); err == nil {
		t.Fatal("oversized transaction accepted")
	}
}

func TestSolanaTx_ShortvecRules(t *testing.T) {
	for _, n := range []int{0, 1, 127, 128, 255, 16383, 16384, 65535} {
		r := &solReader{b: AppendShortvec(nil, n)}
		got, err := r.shortvec()
		if err != nil || got != n || r.off != len(r.b) {
			t.Fatalf("round trip %d: got %d err %v", n, got, err)
		}
	}
	bad := [][]byte{
		{0x80, 0x00},       // alias of 0
		{0xff, 0x80, 0x00}, // alias
		{0xff, 0xff, 0x04}, // > u16
		{0x80, 0x80, 0x80}, // too long
		{0x80},             // truncated
	}
	for _, b := range bad {
		if _, err := (&solReader{b: b}).shortvec(); err == nil {
			t.Fatalf("accepted %x", b)
		}
	}
}

func TestSolanaTx_V0MessageAndLookups(t *testing.T) {
	payer := solTestKey(3)
	m, _ := transferTx(payer, [32]byte{0xBB}, 5)
	m.v0 = true
	raw := signSolTestTx(m.encode(), payer)
	tx, err := ParseSolanaTransaction(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !tx.Versioned || tx.VerifySignatures() != nil {
		t.Fatal("v0 without lookups must parse and verify")
	}
	if _, err := tx.ResolveInstructions(); err != nil {
		t.Fatal(err)
	}

	m.lookups = []SolanaAddressTableLookup{{AccountKey: [32]byte{7}, WritableIndexes: []uint8{0}}}
	m.ixs[0].Accounts = []uint8{0, 3} // index 3 is the lookup key
	raw = signSolTestTx(m.encode(), payer)
	tx, err = ParseSolanaTransaction(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ResolveInstructions(); err == nil {
		t.Fatal("lookup tables must be refused until the program exists")
	}

	// An unknown version is refused.
	enc := m.encode()
	enc[0] = 0x81
	if _, err := ParseSolanaTransaction(signSolTestTx(enc, payer)); err == nil {
		t.Fatal("version 1 accepted")
	}
}

func TestSolanaTx_MultiSignerWritableRules(t *testing.T) {
	// Two signers (second read-only), one writable unsigned, one program.
	a, b := solTestKey(4), solTestKey(5)
	prog := [32]byte{0x50}
	m := solTestMsg{
		header:    SolanaMessageHeader{2, 1, 1},
		keys:      [][32]byte{solPub(a), solPub(b), {0x60}, prog},
		blockhash: [32]byte{1},
		ixs:       []SolanaCompiledInstruction{{ProgramIDIndex: 3, Accounts: []uint8{0, 1, 2}, Data: []byte{1}}},
	}
	tx, err := ParseSolanaTransaction(signSolTestTx(m.encode(), a, b))
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.VerifySignatures(); err != nil {
		t.Fatal(err)
	}
	want := []struct{ s, w bool }{{true, true}, {true, false}, {false, true}, {false, false}}
	for i, x := range want {
		if tx.IsSigner(i) != x.s || tx.IsWritable(i) != x.w {
			t.Fatalf("key %d: signer %v writable %v", i, tx.IsSigner(i), tx.IsWritable(i))
		}
	}
	// Substituting a key the transaction already names is refused.
	if err := tx.SubstituteKey(solPub(a), [32]byte{0x60}); err == nil {
		t.Fatal("substitution creating a duplicate accepted")
	}
	if err := tx.SubstituteKey(solPub(a), [32]byte{0x61}); err != nil || tx.AccountKeys[0] != ([32]byte{0x61}) {
		t.Fatalf("substitution: %v", err)
	}
}

func TestSolanaTx_ValidateBasic(t *testing.T) {
	_, raw := transferTx(solTestKey(1), [32]byte{0xAA}, 1)
	ok := MsgSolanaTransaction{Relayer: "qor1qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq", Transaction: raw}
	_ = ok // the relayer address format is checked in the keeper tests with a real prefix
	bad := MsgSolanaTransaction{Relayer: "nope", Transaction: raw}
	if bad.ValidateBasic() == nil {
		t.Fatal("bad relayer accepted")
	}
}

// A small-order signer key is refused before its signature is checked: for
// such a key anyone can produce a signature the plain RFC 8032 check
// accepts (here the order-2 point, with R = [r]B and S = r, which verifies
// whenever the challenge is even), so it would let anybody act as that
// address.
func TestSolanaTx_SmallOrderSignerKeyRefused(t *testing.T) {
	weak := [32]byte{}
	for i := range weak {
		weak[i] = 0xff
	}
	weak[0], weak[31] = 0xec, 0x7f
	m := solTestMsg{
		header:    SolanaMessageHeader{1, 0, 1},
		keys:      [][32]byte{weak, {0xAA, 1, 2, 3}, SystemProgramAddress},
		blockhash: [32]byte{9, 9, 9},
		ixs: []SolanaCompiledInstruction{{
			ProgramIDIndex: 2, Accounts: []uint8{0, 1}, Data: systemTransferData(1),
		}},
	}
	msg := m.encode()
	forged := false
	for r := byte(1); r < 64 && !forged; r++ {
		var rb [64]byte
		rb[0] = r
		sc, _ := edwards25519.NewScalar().SetUniformBytes(rb[:])
		sig := append(new(edwards25519.Point).ScalarBaseMult(sc).Bytes(), sc.Bytes()...)
		if !ed25519.Verify(weak[:], msg, sig) {
			continue
		}
		forged = true
		raw := append(AppendShortvec(nil, 1), sig...)
		raw = append(raw, msg...)
		tx, err := ParseSolanaTransaction(raw)
		if err != nil {
			t.Fatal(err)
		}
		if err := tx.VerifySignatures(); !errors.Is(err, ErrSolanaTx) {
			t.Fatalf("forged signature for a small-order key accepted: %v", err)
		}
	}
	if !forged {
		t.Fatal("could not build the forgery; the test checks nothing")
	}
}
