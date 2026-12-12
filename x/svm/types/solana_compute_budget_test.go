package types

import (
	"encoding/binary"
	"strings"
	"testing"
)

func cbLimit(u uint32) []byte { return binary.LittleEndian.AppendUint32([]byte{2}, u) }
func cbPrice(p uint64) []byte { return binary.LittleEndian.AppendUint64([]byte{3}, p) }
func cbHeap(b uint32) []byte  { return binary.LittleEndian.AppendUint32([]byte{1}, b) }
func cbLoaded(b uint32) []byte {
	return binary.LittleEndian.AppendUint32([]byte{4}, b)
}

// cbTransferTx is `solana transfer` with ComputeBudget instructions first,
// as solana-cli builds it with --with-compute-unit-price.
func cbTransferTx(t *testing.T, cbData ...[]byte) *SolanaTransaction {
	t.Helper()
	payer := solTestKey(1)
	m := solTestMsg{
		header:    SolanaMessageHeader{1, 0, 2},
		keys:      [][32]byte{solPub(payer), {0xAA, 1}, SystemProgramAddress, ComputeBudgetProgramAddress},
		blockhash: [32]byte{9},
	}
	for _, d := range cbData {
		m.ixs = append(m.ixs, SolanaCompiledInstruction{ProgramIDIndex: 3, Data: d})
	}
	m.ixs = append(m.ixs, SolanaCompiledInstruction{ProgramIDIndex: 2, Accounts: []uint8{0, 1}, Data: systemTransferData(5)})
	tx, err := ParseSolanaTransaction(signSolTestTx(m.encode(), payer))
	if err != nil {
		t.Fatal(err)
	}
	return tx
}

func TestComputeBudget_DefaultsAndValues(t *testing.T) {
	tx := cbTransferTx(t)
	cb, err := tx.ComputeBudget()
	if err != nil || cb.UnitLimit != 200_000 || cb.UnitPrice != 0 || cb.PriorityFee != 0 || cb.Instructions != 0 {
		t.Fatalf("defaults: %+v %v", cb, err)
	}
	if tx.TotalFee(cb) != 5000 {
		t.Fatalf("total fee %d", tx.TotalFee(cb))
	}

	tx = cbTransferTx(t, cbLimit(300), cbPrice(2_500_000))
	cb, err = tx.ComputeBudget()
	// 2.5 lamports per unit x 300 units = 750 lamports.
	if err != nil || cb.UnitLimit != 300 || cb.PriorityFee != 750 || cb.Instructions != 2 {
		t.Fatalf("set: %+v %v", cb, err)
	}
	if tx.TotalFee(cb) != 5750 || !tx.IsComputeBudgetInstruction(0) || tx.IsComputeBudgetInstruction(2) {
		t.Fatal("total fee or instruction kind wrong")
	}

	// The fee rounds up: 1 micro-lamport x 1 unit is 1 lamport.
	tx = cbTransferTx(t, cbLimit(1), cbPrice(1))
	if cb, _ = tx.ComputeBudget(); cb.PriorityFee != 1 {
		t.Fatalf("rounding: %d", cb.PriorityFee)
	}
	// The limit is capped at 1.4M units.
	tx = cbTransferTx(t, cbLimit(5_000_000), cbPrice(1_000_000))
	if cb, _ = tx.ComputeBudget(); cb.UnitLimit != 1_400_000 || cb.PriorityFee != 1_400_000 {
		t.Fatalf("cap: %+v", cb)
	}
	// Heap frame of the default size and a loaded-data limit are accepted.
	tx = cbTransferTx(t, cbHeap(32*1024), cbLoaded(64*1024))
	if _, err := tx.ComputeBudget(); err != nil {
		t.Fatal(err)
	}
}

func TestComputeBudget_Refusals(t *testing.T) {
	for name, data := range map[string][][]byte{
		"empty data":         {{}},
		"deprecated kind 0":  {{0, 1, 2, 3, 4, 5, 6, 7, 8}},
		"unknown kind":       {{9}},
		"short limit":        {{2, 1, 2}},
		"long limit":         {append(cbLimit(1), 0)},
		"short price":        {{3, 1}},
		"long price":         {append(cbPrice(1), 0)},
		"duplicate limit":    {cbLimit(1), cbLimit(2)},
		"duplicate price":    {cbPrice(1), cbPrice(1)},
		"duplicate heap":     {cbHeap(32 * 1024), cbHeap(32 * 1024)},
		"heap not supported": {cbHeap(64 * 1024)},
		"zero loaded limit":  {cbLoaded(0)},
		"duplicate loaded":   {cbLoaded(1), cbLoaded(1)},
	} {
		tx := cbTransferTx(t, data...)
		if _, err := tx.ComputeBudget(); err == nil || !strings.Contains(err.Error(), "instruction") {
			t.Errorf("%s: accepted (%v)", name, err)
		}
	}
}

func TestComputeBudget_PrioritizationFeeArithmetic(t *testing.T) {
	for _, c := range []struct{ price, limit, want uint64 }{
		{0, 1_400_000, 0},
		{1_000_000, 200_000, 200_000},
		{999_999, 1, 1},
		{1_000_001, 1, 2},
		// 128-bit product, no overflow before the division.
		{^uint64(0), 1_000_000, ^uint64(0)},
		// Saturates when the quotient does not fit.
		{^uint64(0), ^uint64(0), ^uint64(0)},
	} {
		if got := SolanaPrioritizationFee(c.price, c.limit); got != c.want {
			t.Errorf("fee(%d,%d) = %d, want %d", c.price, c.limit, got, c.want)
		}
	}
}
