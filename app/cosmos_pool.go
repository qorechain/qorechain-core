package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"

	"github.com/google/btree"

	abci "github.com/cometbft/cometbft/abci/types"
	cmttypes "github.com/cometbft/cometbft/types"

	"cosmossdk.io/log"
	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	sdkmempool "github.com/cosmos/cosmos-sdk/types/mempool"

	"github.com/ethereum/go-ethereum/common"

	evmtypes "github.com/cosmos/evm/x/vm/types"

	gasabstractionmod "github.com/qorechain/qorechain-core/x/gasabstraction"
)

// DefaultCosmosMempoolMaxTxs caps the app-side Cosmos transaction pool. It
// matches the default mempool.size in config.toml.
const DefaultCosmosMempoolMaxTxs = 5000

// cosmosPriorityScale lifts the fee from the 6-decimal EVM denom (uqor) to
// its 18-decimal extended form (aqor) before the division by gas.
const cosmosPriorityScale = 1_000_000_000_000 // 10^12

// feePerGasPriority is a fee in the EVM denom per unit of gas, counted in
// 10^-12 of the denom (aqor for uqor). The cosmos/evm default divides the
// whole-uqor amount, so every price below 1 uqor/gas (the live minimum is
// 0.1) ranked 0 and an equal-priority pool could never evict for a
// better-paying tx. Mempool order only: no state, fee or validity depends on
// it.
func feePerGasPriority(amount math.Int, gas uint64) math.Int {
	if gas == 0 {
		return math.ZeroInt()
	}
	return amount.MulRaw(cosmosPriorityScale).Quo(math.NewIntFromUint64(gas))
}

// cosmosTxPriority is the priority of a Cosmos tx in the app-side pool: fee
// in the EVM denom per unit of gas wanted, on the 18-decimal scale
// (feePerGasPriority); a converted non-native fee counts as the native amount
// the conversion paid. The same value is handed to the cosmos/evm pool and to
// the evicting wrapper, so both rank entries identically.
func cosmosTxPriority(evmDenom func(ctx sdk.Context) string) sdkmempool.TxPriority[math.Int] {
	return sdkmempool.TxPriority[math.Int]{
		GetTxPriority: func(goCtx context.Context, tx sdk.Tx) math.Int {
			ctx := sdk.UnwrapSDKContext(goCtx)
			feeTx, ok := tx.(sdk.FeeTx)
			if !ok || feeTx.GetGas() == 0 {
				return math.ZeroInt()
			}
			// A fee paid in another token and converted by the ante handler
			// ranks by what the conversion paid in the native denom: CheckTx inserts with the post-ante context,
			// which carries it. Without it the tx ranked as if it paid nothing.
			if paid, ok := gasabstractionmod.ConvertedFee(ctx); ok && paid.IsPositive() {
				return feePerGasPriority(paid, feeTx.GetGas())
			}
			found, coin := feeTx.GetFee().Find(evmDenom(ctx))
			if !found {
				return math.ZeroInt()
			}
			return feePerGasPriority(coin.Amount, feeTx.GetGas())
		},
		Compare: func(a, b math.Int) int {
			return a.BigInt().Cmp(b.BigInt())
		},
		MinValue: math.ZeroInt(),
	}
}

// isEVMTx reports whether the unified mempool routes tx to its EVM pool, using
// the same rule as ExperimentalEVMMempool: exactly one message, a
// MsgEthereumTx.
func isEVMTx(tx sdk.Tx) bool {
	msgs := tx.GetMsgs()
	if len(msgs) != 1 {
		return false
	}
	_, ok := msgs[0].(*evmtypes.MsgEthereumTx)
	return ok
}

type poolKey struct {
	sender string
	nonce  uint64
}

type poolEntry struct {
	tx       sdk.Tx
	priority math.Int
	// hash is sha256 of the bytes CheckTx inserted (hasHash false when the
	// insert carried none): what a recheck of those bytes looks up.
	hash    [32]byte
	hasHash bool
}

// senderEntries is one sender's indexed txs and the tail item (its highest
// nonce) currently in the tails tree.
type senderEntries struct {
	nonces map[uint64]poolEntry
	tail   tailItem
}

// tailItem orders senders' tail entries for eviction: lowest priority first,
// then the higher nonce, then the lexically larger sender, so the choice does
// not depend on insertion or map order.
type tailItem struct {
	priority math.Int
	nonce    uint64
	sender   string
}

func tailLess(a, b tailItem) bool {
	if !a.priority.Equal(b.priority) {
		return a.priority.LT(b.priority)
	}
	if a.nonce != b.nonce {
		return a.nonce > b.nonce
	}
	return a.sender > b.sender
}

// evictingMempool wraps the unified EVM+Cosmos mempool so that a full Cosmos
// pool does not lock out fee-paying users.
//
// The Cosmos side is a PriorityNonceMempool bounded by MaxTx. When it is full
// it refuses every new tx, so a spammer who fills it at the floor price would
// delay everyone else until the pool drains. When an insert is refused for
// capacity, this wrapper evicts the lowest-priority tail entry (the highest
// nonce of some other sender, so no sender is left with a gap) provided the
// newcomer pays strictly more per gas, then retries. EVM transactions pass
// straight through; the EVM pool has its own limits.
//
// The wrapper keeps a small index of the Cosmos entries it has seen go in. All
// Cosmos inserts and removals reach the pool through baseapp's mempool, which
// is this wrapper, so the index follows the pool. If it ever drifts, eviction
// of a stale entry reports not-found, the entry is dropped and the next
// candidate is tried.
type evictingMempool struct {
	sdkmempool.ExtMempool

	priority sdkmempool.TxPriority[math.Int]
	signers  sdkmempool.SignerExtractionAdapter
	logger   log.Logger

	mtx     sync.Mutex
	entries map[string]*senderEntries
	tails   *btree.BTreeG[tailItem]
	// byHash indexes the entries by the sha256 of their CheckTx bytes.
	byHash map[[32]byte]poolKey
}

var _ sdkmempool.ExtMempool = (*evictingMempool)(nil)

func newEvictingMempool(inner sdkmempool.ExtMempool, priority sdkmempool.TxPriority[math.Int], logger log.Logger) *evictingMempool {
	return &evictingMempool{
		ExtMempool: inner,
		priority:   priority,
		signers:    sdkmempool.NewDefaultSignerExtractionAdapter(),
		logger:     logger,
		entries:    make(map[string]*senderEntries),
		tails:      btree.NewG(8, tailLess),
		byHash:     make(map[[32]byte]poolKey),
	}
}

// key mirrors how PriorityNonceMempool indexes a tx: first signer, and the
// nonce ChooseNonce picks for it.
func (m *evictingMempool) key(tx sdk.Tx) (poolKey, error) {
	sigs, err := m.signers.GetSigners(tx)
	if err != nil {
		return poolKey{}, err
	}
	if len(sigs) == 0 {
		return poolKey{}, fmt.Errorf("tx must have at least one signer")
	}
	nonce, err := sdkmempool.ChooseNonce(sigs[0].Sequence, tx)
	if err != nil {
		return poolKey{}, err
	}
	return poolKey{sender: sigs[0].Signer.String(), nonce: nonce}, nil
}

// maxEvictAttempts bounds how many stale index entries one insert may skip
// over before giving up.
const maxEvictAttempts = 4

func (m *evictingMempool) Insert(ctx context.Context, tx sdk.Tx) error {
	if isEVMTx(tx) {
		return m.ExtMempool.Insert(ctx, tx)
	}

	m.mtx.Lock()
	defer m.mtx.Unlock()

	err := m.ExtMempool.Insert(ctx, tx)
	if err == nil {
		m.record(ctx, tx)
		return nil
	}
	if !errors.Is(err, sdkmempool.ErrMempoolTxMaxCapacity) {
		return err
	}

	k, kerr := m.key(tx)
	if kerr != nil {
		return err
	}
	p := m.priorityOf(ctx, tx)

	for attempt := 0; attempt < maxEvictAttempts; attempt++ {
		victimKey, victim, ok := m.victim(k.sender, p)
		if !ok {
			return err
		}
		rerr := m.ExtMempool.Remove(victim.tx)
		m.forget(victimKey)
		if rerr != nil {
			if errors.Is(rerr, sdkmempool.ErrTxNotFound) {
				continue // stale index entry; try the next one
			}
			return err
		}

		ierr := m.ExtMempool.Insert(ctx, tx)
		if ierr != nil {
			// The victim is gone either way; report why the newcomer failed.
			return ierr
		}
		m.record(ctx, tx)
		m.logger.Debug("cosmos mempool full, evicted lowest-priority tx",
			"evicted_sender", victimKey.sender,
			"evicted_nonce", victimKey.nonce,
			"evicted_priority", victim.priority.String(),
			"new_priority", p.String(),
		)
		return nil
	}
	return err
}

// Remove is also what baseapp calls from block execution, for every
// transaction of the block after its ante handler, and an error other than
// not-found or a panic there fails the transaction. What the pool does to
// answer is this node's own business: the EVM pool checks its own view of
// the latest state, which no other node shares (what it holds, how much it
// has read). So a panic in the pool is never let out: it is logged and the
// transaction is left to the pool, which drops it once the block's nonces
// make it stale. Every other answer is passed on unchanged.
func (m *evictingMempool) Remove(tx sdk.Tx) (err error) {
	defer func() {
		if r := recover(); r != nil {
			m.logger.Error("mempool removal failed; the transaction is left to the pool", "panic", fmt.Sprint(r))
			err = nil
		}
	}()
	err = m.ExtMempool.Remove(tx)
	if isEVMTx(tx) {
		return err
	}
	if err == nil || errors.Is(err, sdkmempool.ErrTxNotFound) {
		if k, kerr := m.key(tx); kerr == nil {
			m.mtx.Lock()
			m.forget(k)
			m.mtx.Unlock()
		}
	}
	return err
}

// priorityOf ranks tx for the index. The priority reads the EVM denom from the
// store; on the CheckTx context that read would be charged to the tx's gas
// meter after the pool has already taken the tx, so it runs on a copy with an
// infinite meter. The pool's own ranking of the same tx is left as it was.
func (m *evictingMempool) priorityOf(ctx context.Context, tx sdk.Tx) math.Int {
	if sdkCtx, ok := ctx.(sdk.Context); ok {
		ctx = sdkCtx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	}
	return m.priority.GetTxPriority(ctx, tx)
}

func (m *evictingMempool) record(ctx context.Context, tx sdk.Tx) {
	k, err := m.key(tx)
	if err != nil {
		return
	}
	se, ok := m.entries[k.sender]
	if !ok {
		se = &senderEntries{nonces: make(map[uint64]poolEntry)}
		m.entries[k.sender] = se
	}
	e := poolEntry{tx: tx, priority: m.priorityOf(ctx, tx)}
	if sdkCtx, isSDK := ctx.(sdk.Context); isSDK && len(sdkCtx.TxBytes()) > 0 {
		e.hash, e.hasHash = sha256.Sum256(sdkCtx.TxBytes()), true
	}
	// A replacement at the same sender and nonce takes the old bytes' place.
	if old, had := se.nonces[k.nonce]; had && old.hasHash {
		delete(m.byHash, old.hash)
	}
	se.nonces[k.nonce] = e
	if e.hasHash {
		m.byHash[e.hash] = k
	}
	m.retail(k.sender, se, ok)
}

func (m *evictingMempool) forget(k poolKey) {
	se, ok := m.entries[k.sender]
	if !ok {
		return
	}
	e, ok := se.nonces[k.nonce]
	if !ok {
		return
	}
	if e.hasHash {
		delete(m.byHash, e.hash)
	}
	delete(se.nonces, k.nonce)
	if len(se.nonces) == 0 {
		m.tails.Delete(se.tail)
		delete(m.entries, k.sender)
		return
	}
	m.retail(k.sender, se, true)
}

// retail puts the sender's current highest nonce in the tails tree in place
// of the previous one.
func (m *evictingMempool) retail(sender string, se *senderEntries, hadTail bool) {
	if hadTail {
		m.tails.Delete(se.tail)
	}
	first := true
	var top uint64
	for n := range se.nonces {
		if first || n > top {
			top, first = n, false
		}
	}
	se.tail = tailItem{priority: se.nonces[top].priority, nonce: top, sender: sender}
	m.tails.ReplaceOrInsert(se.tail)
}

// size is the number of indexed entries.
func (m *evictingMempool) size() int {
	n := 0
	for _, se := range m.entries {
		n += len(se.nonces)
	}
	return n
}

// victim picks the lowest-priority tail entry of another sender whose priority
// is strictly below p. The tails tree is ordered for exactly this, so the walk
// stops at the first candidate (or skips only the newcomer's own sender).
func (m *evictingMempool) victim(newSender string, p math.Int) (poolKey, poolEntry, bool) {
	var (
		best  poolKey
		entry poolEntry
		found bool
	)
	m.tails.Ascend(func(it tailItem) bool {
		if !it.priority.LT(p) {
			return false
		}
		if it.sender == newSender {
			return true
		}
		best = poolKey{sender: it.sender, nonce: it.nonce}
		entry = m.entries[it.sender].nonces[it.nonce]
		found = true
		return false
	})
	return best, entry, found
}

// recoveringCheckTxHandler answers a CheckTx whose handler panicked with a
// refusal instead of letting the panic out. The EVM pool's handler sends a
// nonce-gapped transaction to the pool outside baseapp's own recovery, and
// a panic there (the pool reads its own view of the latest state) left
// CheckTx and stopped the node. Nothing a refused CheckTx does reaches
// state.
//
// The panic is logged at error level with what an operator needs to find
// the transaction and the faulty path: the transaction hash (as the RPC
// reports it), its size, the check type (new or recheck), the panic value
// and its type, and the stack of the panicking goroutine. A recovered
// panic is a bug in the pool, not an expected refusal.
func recoveringCheckTxHandler(inner sdk.CheckTxHandler, logger log.Logger) sdk.CheckTxHandler {
	return func(runTx sdk.RunTx, req *abci.RequestCheckTx) (res *abci.ResponseCheckTx, err error) {
		defer func() {
			if r := recover(); r != nil {
				var txBytes []byte
				checkType := abci.CheckTxType_New
				if req != nil {
					txBytes, checkType = req.Tx, req.Type
				}
				logger.Error("CheckTx handler panicked; the transaction is refused",
					"tx_hash", fmt.Sprintf("%X", cmttypes.Tx(txBytes).Hash()),
					"tx_bytes", len(txBytes),
					"check_type", checkType.String(),
					"panic", fmt.Sprint(r),
					"panic_type", fmt.Sprintf("%T", r),
					"stack", string(debug.Stack()))
				res, err = sdkerrors.ResponseCheckTxWithEvents(
					sdkerrors.ErrPanic.Wrapf("mempool: %v", r), 0, 0, nil, false), nil
			}
		}()
		return inner(runTx, req)
	}
}

// errNotInAppMempool answers a recheck of a transaction the application
// mempool no longer holds. Node-local: it only decides what this node's
// consensus-engine mempool keeps.
var errNotInAppMempool = sdkerrors.ErrInvalidRequest.Wrap(
	"the transaction is no longer in this node's application mempool (removed by a block proposal, " +
		"a capacity eviction or the EVM pool); it is dropped from the consensus engine's mempool")

// holdsCosmosTx reports whether the Cosmos side of the pool holds exactly
// these bytes: a hash recorded at insert, or, for an entry inserted without
// bytes, the same sender and nonce.
func (m *evictingMempool) holdsCosmosTx(txBytes []byte, tx sdk.Tx) bool {
	m.mtx.Lock()
	defer m.mtx.Unlock()
	if _, ok := m.byHash[sha256.Sum256(txBytes)]; ok {
		return true
	}
	if tx == nil {
		return false
	}
	k, err := m.key(tx)
	if err != nil {
		return false
	}
	se, ok := m.entries[k.sender]
	if !ok {
		return false
	}
	e, ok := se.nonces[k.nonce]
	return ok && !e.hasHash
}

// recheckEvictsAbsent ends, on recheck, the life of a transaction that the
// consensus engine's mempool still holds but the application mempool (the
// only source of this node's proposals) has dropped. The consensus engine keeps a
// transaction until it is included or fails a recheck, and the SDK's recheck
// never inserts into the application mempool; so a transaction that the
// proposal handler removed as invalid in one proposal, that the evicting
// wrapper displaced for a better-paying one, or that the EVM pool dropped,
// stayed in the engine's mempool forever: never proposed by this node, never
// rechecked away, and holding the sender's sequence in the CheckTx state
// (a load run left about 4,760 such transactions on every node).
//
// The answer is a refusal without running the transaction (the CheckTx state
// is not advanced for it). Only recheck is affected: a new transaction runs
// as before and is inserted by baseapp. CheckTx is node-local; nothing here
// reaches DeliverTx, FinalizeBlock or a proposal's contents.
func recheckEvictsAbsent(inner sdk.CheckTxHandler, mp *evictingMempool, decode sdk.TxDecoder,
	evmHas func(common.Hash) bool, logger log.Logger) sdk.CheckTxHandler {
	return func(runTx sdk.RunTx, req *abci.RequestCheckTx) (*abci.ResponseCheckTx, error) {
		if req == nil || req.Type != abci.CheckTxType_Recheck || mp == nil || mp.inAppPool(req.Tx, decode, evmHas) {
			return inner(runTx, req)
		}
		logger.Debug("recheck: transaction no longer in the application mempool, evicted",
			"tx_hash", fmt.Sprintf("%X", cmttypes.Tx(req.Tx).Hash()))
		return sdkerrors.ResponseCheckTxWithEvents(errNotInAppMempool, 0, 0, nil, false), nil
	}
}

// inAppPool reports whether the application mempool holds txBytes: the
// Cosmos side by the bytes CheckTx inserted, the EVM side (one
// MsgEthereumTx, the rule ExperimentalEVMMempool routes by) by the Ethereum
// transaction's hash in the EVM pool. Bytes that do not decode were never
// admitted, so they are not held.
func (m *evictingMempool) inAppPool(txBytes []byte, decode sdk.TxDecoder, evmHas func(common.Hash) bool) bool {
	if m.holdsCosmosTx(txBytes, nil) {
		return true
	}
	if decode == nil {
		return true // cannot tell: keep the old behaviour
	}
	tx, err := decode(txBytes)
	if err != nil {
		return false
	}
	if isEVMTx(tx) {
		if evmHas == nil {
			return true
		}
		msg := tx.GetMsgs()[0].(*evmtypes.MsgEthereumTx)
		return evmHas(msg.AsTransaction().Hash())
	}
	return m.holdsCosmosTx(txBytes, tx)
}

// AppMempoolHoldsHash reports whether this node's application mempool holds
// the Cosmos transaction whose CheckTx bytes have sha256 h, by the index
// alone (the relayer keeps the hash of every carrier it tracks, which
// CheckTx always inserts with its bytes): the same answer a recheck of
// those bytes gets (recheckEvictsAbsent). known is false when the node runs
// without the indexing pool (no application mempool). Node-local and
// read-only: the SVM relayer asks it to tell a carrier that is in the
// mempool from a copy the consensus engine's cache only remembers
// (keep-invalid-txs-in-cache), without broadcasting. It describes this
// node's mempool only: a relayer sending to another node's RPC
// (svm-rpc.relayer-node not on a loopback address) does not use it.
func (app *QoreChainApp) AppMempoolHoldsHash(h [32]byte) (held, known bool) {
	mp, ok := app.Mempool().(*evictingMempool)
	if !ok || mp == nil {
		return false, false
	}
	mp.mtx.Lock()
	defer mp.mtx.Unlock()
	_, held = mp.byHash[h]
	return held, true
}
