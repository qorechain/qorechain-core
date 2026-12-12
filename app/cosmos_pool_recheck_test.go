package app

import (
	"fmt"
	"testing"

	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/ethereum/go-ethereum/common"

	"cosmossdk.io/log"

	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
)

// recheckHarness is a CheckTx handler chain over a real evicting pool with
// memTx transactions: inner stands for the EVM pool's handler (it counts the
// transactions it ran), decode maps the bytes back to the memTx.
type recheckHarness struct {
	m       *evictingMempool
	byBytes map[string]*memTx
	ran     int
	h       sdk.CheckTxHandler
}

func newRecheckHarness(maxTx int) *recheckHarness {
	m, _ := newTestEvicting(maxTx)
	r := &recheckHarness{m: m, byBytes: map[string]*memTx{}}
	inner := func(sdk.RunTx, *abci.RequestCheckTx) (*abci.ResponseCheckTx, error) {
		r.ran++
		return &abci.ResponseCheckTx{}, nil
	}
	decode := func(bz []byte) (sdk.Tx, error) {
		if tx, ok := r.byBytes[string(bz)]; ok {
			return tx, nil
		}
		return nil, fmt.Errorf("undecodable")
	}
	r.h = recheckEvictsAbsent(inner, m, decode, func(common.Hash) bool { return false }, log.NewNopLogger())
	return r
}

func (r *recheckHarness) bytesOf(tx *memTx) []byte {
	bz := []byte(fmt.Sprintf("memtx-%d-%s-%d", tx.id, tx.signer, tx.seq))
	r.byBytes[string(bz)] = tx
	return bz
}

// insert is what baseapp's CheckTx does for a new transaction: the pool
// insert carries the transaction's bytes in the context.
func (r *recheckHarness) insert(t *testing.T, tx *memTx) []byte {
	t.Helper()
	bz := r.bytesOf(tx)
	if err := r.m.Insert(proposalCtx(-1).WithTxBytes(bz), tx); err != nil {
		t.Fatal(err)
	}
	return bz
}

func (r *recheckHarness) recheck(t *testing.T, bz []byte) *abci.ResponseCheckTx {
	t.Helper()
	res, err := r.h(nil, &abci.RequestCheckTx{Tx: bz, Type: abci.CheckTxType_Recheck})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// The stuck transaction (seen after a load run): the consensus engine's mempool still
// holds a transaction the application mempool has dropped. Before the fix a
// recheck ran it and kept it (the consensus engine drops a transaction only on a
// failed recheck), so it stayed forever; now the recheck refuses it without
// running it, for each way the pool loses a transaction: removed by a block
// proposal, displaced by the capacity eviction, replaced at its nonce.
func TestRecheckEvictsTransactionsTheAppPoolDropped(t *testing.T) {
	r := newRecheckHarness(3)
	a0 := &memTx{id: 1, signer: addr(1), seq: 0, fee: 5}
	a1 := &memTx{id: 2, signer: addr(1), seq: 1, fee: 5}
	b0 := &memTx{id: 3, signer: addr(2), seq: 0, fee: 1}
	bzA0, bzA1, bzB0 := r.insert(t, a0), r.insert(t, a1), r.insert(t, b0)

	// Held: rechecked as before (the inner handler runs).
	for _, bz := range [][]byte{bzA0, bzA1, bzB0} {
		if res := r.recheck(t, bz); res.Code != 0 {
			t.Fatalf("a held transaction refused on recheck: %s", res.Log)
		}
	}
	if r.ran != 3 {
		t.Fatalf("inner handler ran %d times, want 3", r.ran)
	}

	// 1. Removed by the proposal handler (invalid in a proposal).
	if err := r.m.Remove(a1); err != nil {
		t.Fatal(err)
	}
	res := r.recheck(t, bzA1)
	if res.Code != sdkerrors.ErrInvalidRequest.ABCICode() || r.ran != 3 {
		t.Fatalf("dropped transaction kept on recheck (code %d, ran %d)", res.Code, r.ran)
	}

	// 2. Displaced by the capacity eviction: a better-paying newcomer takes
	// b0's place (the pool is full at 3).
	c0 := &memTx{id: 4, signer: addr(3), seq: 0, fee: 9}
	bzC0 := r.insert(t, &memTx{id: 9, signer: addr(4), seq: 0, fee: 5}) // fills the pool
	_ = bzC0
	if err := r.m.Insert(proposalCtx(-1).WithTxBytes(r.bytesOf(c0)), c0); err != nil {
		t.Fatal(err)
	}
	if res := r.recheck(t, bzB0); res.Code == 0 {
		t.Fatal("an evicted transaction survived the recheck")
	}
	if res := r.recheck(t, r.bytesOf(c0)); res.Code != 0 {
		t.Fatalf("the newcomer refused: %s", res.Log)
	}

	// 3. Replaced at the same sender and nonce: the old bytes go, the new stay.
	a0b := &memTx{id: 5, signer: addr(1), seq: 0, fee: 50}
	bzA0b := r.bytesOf(a0b)
	if err := r.m.Insert(proposalCtx(-1).WithTxBytes(bzA0b), a0b); err != nil {
		t.Fatal(err)
	}
	if res := r.recheck(t, bzA0); res.Code == 0 {
		t.Fatal("replaced bytes survived the recheck")
	}
	if res := r.recheck(t, bzA0b); res.Code != 0 {
		t.Fatalf("replacement refused: %s", res.Log)
	}

	// Bytes that never decode were never admitted.
	if res := r.recheck(t, []byte("junk")); res.Code == 0 {
		t.Fatal("undecodable bytes kept")
	}

	// A new transaction is never affected, held or not.
	ran := r.ran
	if res, _ := r.h(nil, &abci.RequestCheckTx{Tx: bzA1, Type: abci.CheckTxType_New}); res.Code != 0 || r.ran != ran+1 {
		t.Fatal("CheckTx New no longer runs the transaction")
	}
}

// An entry inserted without bytes in its context (no hash) is still found
// by its sender and nonce, so the recheck keeps it: the fix never drops a
// transaction the pool holds.
func TestRecheckKeepsAnEntryInsertedWithoutBytes(t *testing.T) {
	r := newRecheckHarness(10)
	tx := &memTx{id: 1, signer: addr(1), seq: 7, fee: 5}
	bz := r.bytesOf(tx)
	if err := r.m.Insert(proposalCtx(-1), tx); err != nil {
		t.Fatal(err)
	}
	if res := r.recheck(t, bz); res.Code != 0 {
		t.Fatalf("held entry refused: %s", res.Log)
	}
	if err := r.m.Remove(tx); err != nil {
		t.Fatal(err)
	}
	if res := r.recheck(t, bz); res.Code == 0 {
		t.Fatal("removed entry kept")
	}
}

// The hash index follows the pool: inserts, removals, evictions and
// replacements leave it the same size as the entry index.
func TestEvictingMempoolHashIndexFollowsThePool(t *testing.T) {
	r := newRecheckHarness(4)
	var txs []*memTx
	for i := 0; i < 12; i++ {
		tx := &memTx{id: i, signer: addr(i % 5), seq: uint64(i / 5), fee: int64(1 + i%4)}
		bz := r.bytesOf(tx)
		_ = r.m.Insert(proposalCtx(-1).WithTxBytes(bz), tx)
		txs = append(txs, tx)
		if i%3 == 2 {
			_ = r.m.Remove(txs[i-1])
		}
		r.m.mtx.Lock()
		n, h := r.m.size(), len(r.m.byHash)
		r.m.mtx.Unlock()
		if n != h {
			t.Fatalf("step %d: %d entries, %d hashes", i, n, h)
		}
	}
}
