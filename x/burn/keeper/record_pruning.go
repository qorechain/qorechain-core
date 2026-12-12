package keeper

import (
	"strconv"

	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/burn/types"
)

// RecordPruningEnabled answers, per block and from chain state, whether old
// per-burn records are pruned (feature burn-record-pruning).
// Unset or false keeps every record forever, as before.
var RecordPruningEnabled func(ctx sdk.Context) bool

func recordPruningOn(ctx sdk.Context) bool {
	return RecordPruningEnabled != nil && RecordPruningEnabled(ctx)
}

const (
	// BurnRecordRetentionBlocks is how far back per-burn records are kept.
	// The records back only the paginated records query (the cumulative
	// BurnStats are separate and never pruned); older history lives in the
	// emitted events and the indexer.
	BurnRecordRetentionBlocks int64 = 1_000_000
	// MaxBurnRecordPrunesPerBurn bounds the deletions one burn performs, so a
	// burn's cost does not depend on the backlog. Each burn writes one record
	// and may delete this many, so any backlog drains.
	MaxBurnRecordPrunesPerBurn = 16
)

// pruneBurnRecords deletes up to MaxBurnRecordPrunesPerBurn records older
// than the retention window. Keys are BurnRecordPrefix + "%020d/..." with
// the height first, zero-padded, so a forward iteration meets the oldest
// first and stops at the first one inside the window.
//
// It runs on an infinite gas meter: the work is bounded by the constant above,
// and charging it to whichever transaction happened to burn would make that
// transaction's gas depend on unrelated history.
func (k Keeper) pruneBurnRecords(ctx sdk.Context) {
	cutoff := ctx.BlockHeight() - BurnRecordRetentionBlocks
	if cutoff <= 0 {
		return
	}
	free := ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	store := free.KVStore(k.storeKey)
	it := storetypes.KVStorePrefixIterator(store, types.BurnRecordPrefix)
	var doomed [][]byte
	for ; it.Valid() && len(doomed) < MaxBurnRecordPrunesPerBurn; it.Next() {
		h, ok := burnRecordHeight(it.Key()[len(types.BurnRecordPrefix):])
		if ok && h >= cutoff {
			break
		}
		// A key that does not parse was not written by addBurnRecord; it sorts
		// where it sorts and is removed with the old ones rather than blocking
		// the prune behind it forever.
		doomed = append(doomed, append([]byte{}, it.Key()...))
	}
	it.Close()
	for _, key := range doomed {
		store.Delete(key)
	}
}

// burnRecordHeight reads the zero-padded height at the start of a record key
// suffix.
func burnRecordHeight(suffix []byte) (int64, bool) {
	if len(suffix) < 20 {
		return 0, false
	}
	h, err := strconv.ParseInt(string(suffix[:20]), 10, 64)
	if err != nil {
		return 0, false
	}
	return h, true
}
