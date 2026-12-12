package app

import (
	"crypto/sha256"
	"testing"

	dbm "github.com/cosmos/cosmos-db"

	"cosmossdk.io/log"

	"github.com/cosmos/cosmos-sdk/baseapp"
	"github.com/cosmos/cosmos-sdk/runtime"
)

// AppMempoolHoldsHash: the SVM relayer asks
// the application mempool's own index whether a carrier is in the mempool,
// instead of reading the consensus engine's "tx already exists in cache"
// (with keep-invalid-txs-in-cache that cache remembers dropped carriers). The
// answer follows inserts, removals and evictions; a node without the
// indexing pool says it cannot tell.
func TestAppMempoolHoldsFollowsTheIndex(t *testing.T) {
	r := newRecheckHarness(10)
	bapp := baseapp.NewBaseApp("holds-test", log.NewNopLogger(), dbm.NewMemDB(), nil)
	a := &QoreChainApp{App: &runtime.App{BaseApp: bapp}}
	if _, known := a.AppMempoolHoldsHash([32]byte{1}); known {
		t.Fatal("a node without the indexing pool claims to know")
	}
	a.SetMempool(r.m)
	tx := &memTx{id: 1, signer: addr(1), seq: 0, fee: 2}
	bz := r.insert(t, tx)
	if held, known := a.AppMempoolHoldsHash(sha256.Sum256(bz)); !held || !known {
		t.Fatalf("an inserted carrier: held %v known %v", held, known)
	}
	if err := r.m.Remove(tx); err != nil {
		t.Fatal(err)
	}
	if held, known := a.AppMempoolHoldsHash(sha256.Sum256(bz)); held || !known {
		t.Fatalf("a removed carrier: held %v known %v", held, known)
	}
}
