package types

import (
	"runtime"
	"testing"
)

// FuzzParseSolanaTransaction : the Solana wire parser,
// reached from MsgSolanaTransaction in the ante handler, never panics on any
// input, and what it accepts is bounded and consistent: within the packet
// size, signatures equal to the required signers, at most SolanaMaxTxAccounts
// accounts, every index in range, and the message bytes a suffix of the input.
func FuzzParseSolanaTransaction(f *testing.F) {
	payer := solTestKey(1)
	_, raw := transferTx(payer, solPub(solTestKey(2)), 5)
	f.Add(raw)
	f.Add([]byte{})
	f.Add([]byte{0x01})
	f.Add([]byte{0xff, 0xff, 0x03})
	f.Add(append([]byte{0x80}, raw...))
	f.Fuzz(func(t *testing.T, raw []byte) {
		tx, err := ParseSolanaTransaction(raw)
		if err != nil {
			if tx != nil {
				t.Fatal("a refused transaction came back non-nil")
			}
			return
		}
		if len(raw) > SolanaPacketDataSize {
			t.Fatalf("accepted %d bytes", len(raw))
		}
		if len(tx.Signatures) == 0 || len(tx.Signatures) != int(tx.Header.NumRequiredSignatures) {
			t.Fatalf("signatures %d, required %d", len(tx.Signatures), tx.Header.NumRequiredSignatures)
		}
		total := len(tx.AccountKeys) + tx.numLookupKeys()
		if total > SolanaMaxTxAccounts || len(tx.Signatures) > len(tx.AccountKeys) {
			t.Fatalf("accounts %d (static %d), signatures %d", total, len(tx.AccountKeys), len(tx.Signatures))
		}
		for i, ix := range tx.Instructions {
			if ix.ProgramIDIndex == 0 || int(ix.ProgramIDIndex) >= len(tx.AccountKeys) {
				t.Fatalf("instruction %d: program index %d", i, ix.ProgramIDIndex)
			}
			for _, a := range ix.Accounts {
				if int(a) >= total {
					t.Fatalf("instruction %d: account index %d of %d", i, a, total)
				}
			}
		}
		if n := len(tx.MessageBytes); n == 0 || n > len(raw) || string(raw[len(raw)-n:]) != string(tx.MessageBytes) {
			t.Fatal("message bytes are not the tail of the input")
		}
		// Accessors on an accepted transaction must not panic either.
		_ = tx.Fee()
		_ = tx.FeePayer()
		_ = tx.MessageHash()
		_ = tx.SignatureBase58()
		_ = tx.VerifySignatures()
	})
}

// A packet that claims the largest counts allocates no more than its bytes
// can hold, and is still refused.
func TestSolanaTx_ClaimedCountsDoNotSizeAllocations(t *testing.T) {
	// 65535 signatures claimed (compact-u16 0xff 0xff 0x03), 10 bytes of data.
	raw := append([]byte{0xff, 0xff, 0x03}, make([]byte, 10)...)
	if _, err := ParseSolanaTransaction(raw); err == nil {
		t.Fatal("accepted")
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := 0; i < 10; i++ {
		_, _ = ParseSolanaTransaction(raw)
	}
	runtime.ReadMemStats(&after)
	if d := after.TotalAlloc - before.TotalAlloc; d > 64<<10 {
		t.Fatalf("10 parses of a 13-byte packet allocated %d bytes", d)
	}
}
