// Package keeper implements the production AMM keeper: constant-product
// (Uniswap-V2-style) and StableSwap (Curve-style, n=2) pools. All math is
// integer (cosmossdk.io/math, and math/big in the v3.2.2 swap path) so it is
// bit-exact across validator nodes: no floats, no platform-dependent
// operations, no goroutines that touch consensus state.
//
// Pool creation accepts both pool types. Below the v3.2.2 plan height the swap
// handlers run their historical code (swap_legacy.go); from it, the
// amm-swap-integrity switch binds both denominations to the pool and prices
// StableSwap pools with the stable invariant in both directions (swap_v2.go).
package keeper

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"sort"

	"cosmossdk.io/log"
	"cosmossdk.io/math"
	"cosmossdk.io/store/prefix"
	storetypes "cosmossdk.io/store/types"

	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
	bankkeeper "github.com/cosmos/cosmos-sdk/x/bank/keeper"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
)

// bankKeeper is the part of x/bank the keeper moves coins with. The
// application passes the SDK's BaseKeeper; tests may pass a ledger of their
// own to check the module balance against the pool reserves.
type bankKeeper interface {
	SendCoinsFromAccountToModule(ctx context.Context, sender sdk.AccAddress, recipient string, amt sdk.Coins) error
	SendCoinsFromModuleToAccount(ctx context.Context, sender string, recipient sdk.AccAddress, amt sdk.Coins) error
	SendCoinsFromModuleToModule(ctx context.Context, sender, recipient string, amt sdk.Coins) error
	BurnCoins(ctx context.Context, moduleName string, amt sdk.Coins) error
}

// Keeper is the production AMM keeper.
type Keeper struct {
	cdc      codec.Codec
	storeKey storetypes.StoreKey
	bank     bankKeeper
	logger   log.Logger
}

// NewKeeper constructs a new AMM keeper.
func NewKeeper(cdc codec.Codec, storeKey storetypes.StoreKey, bank bankkeeper.BaseKeeper, logger log.Logger) Keeper {
	return newKeeper(cdc, storeKey, bank, logger)
}

func newKeeper(cdc codec.Codec, storeKey storetypes.StoreKey, bank bankKeeper, logger log.Logger) Keeper {
	return Keeper{
		cdc:      cdc,
		storeKey: storeKey,
		bank:     bank,
		logger:   logger.With("module", "x/amm"),
	}
}

// Logger returns the module's scoped logger.
func (k Keeper) Logger() log.Logger { return k.logger }

// ----- KV-store helpers -----

func (k Keeper) store(ctx sdk.Context) storetypes.KVStore {
	return ctx.KVStore(k.storeKey)
}

func u64Bytes(n uint64) []byte {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], n)
	return b[:]
}

func u64FromBytes(b []byte) uint64 {
	if len(b) != 8 {
		return 0
	}
	return binary.BigEndian.Uint64(b)
}

func poolKey(id uint64) []byte {
	return append(append([]byte{}, ammtypes.PoolPrefix...), u64Bytes(id)...)
}
func poolByDenomKey(a, b string) []byte {
	x, y := ammtypes.SortedDenomTuple(a, b)
	return append(append(append([]byte{}, ammtypes.PoolByDenomPrefix...), []byte(x)...), append([]byte{0x00}, []byte(y)...)...)
}
func poolByLPDenomKey(d string) []byte {
	return append(append([]byte{}, ammtypes.PoolByLPDenomPrefix...), []byte(d)...)
}
func poolsByCreatorPrefix(addr sdk.AccAddress) []byte {
	return append(append([]byte{}, ammtypes.PoolsByCreatorPrefix...), addr.Bytes()...)
}
func poolsByCreatorKey(addr sdk.AccAddress, id uint64) []byte {
	return append(poolsByCreatorPrefix(addr), u64Bytes(id)...)
}
func lpBalanceKey(poolID uint64, holder sdk.AccAddress) []byte {
	return append(append(append([]byte{}, ammtypes.LPBalancePrefix...), u64Bytes(poolID)...), holder.Bytes()...)
}
func pausedPoolKey(id uint64) []byte {
	return append(append([]byte{}, ammtypes.PausedPoolPrefix...), u64Bytes(id)...)
}

// ----- Params -----

// GetParams returns the current module Params, or DefaultParams if unset.
func (k Keeper) GetParams(ctx sdk.Context) ammtypes.Params {
	bz := k.store(ctx).Get(ammtypes.ParamsKey)
	if len(bz) == 0 {
		return ammtypes.DefaultParams()
	}
	var p ammtypes.Params
	if err := json.Unmarshal(bz, &p); err != nil {
		k.logger.Error("failed to unmarshal params; falling back to default", "err", err)
		return ammtypes.DefaultParams()
	}
	return p
}

// SetParams persists the given Params after validating them.
func (k Keeper) SetParams(ctx sdk.Context, p ammtypes.Params) error {
	if err := p.Validate(); err != nil {
		return err
	}
	bz, err := json.Marshal(p)
	if err != nil {
		return err
	}
	k.store(ctx).Set(ammtypes.ParamsKey, bz)
	return nil
}

// ----- Pool storage -----

func (k Keeper) writePool(ctx sdk.Context, p ammtypes.Pool) error {
	if err := p.Validate(); err != nil {
		return fmt.Errorf("pool validate: %w", err)
	}
	bz, err := json.Marshal(p)
	if err != nil {
		return err
	}
	st := k.store(ctx)
	st.Set(poolKey(p.ID), bz)
	st.Set(poolByDenomKey(p.TokenA, p.TokenB), u64Bytes(p.ID))
	st.Set(poolByLPDenomKey(p.LPDenom), u64Bytes(p.ID))
	creatorAddr, err := sdk.AccAddressFromBech32(p.Creator)
	if err == nil {
		st.Set(poolsByCreatorKey(creatorAddr, p.ID), []byte{1})
	}
	return nil
}

// GetPool reads a pool by ID.
func (k Keeper) GetPool(ctx sdk.Context, id uint64) (ammtypes.Pool, bool) {
	bz := k.store(ctx).Get(poolKey(id))
	if len(bz) == 0 {
		return ammtypes.Pool{}, false
	}
	var p ammtypes.Pool
	if err := json.Unmarshal(bz, &p); err != nil {
		return ammtypes.Pool{}, false
	}
	return p, true
}

// GetPoolByDenoms looks up a pool by either denom ordering.
func (k Keeper) GetPoolByDenoms(ctx sdk.Context, a, b string) (ammtypes.Pool, bool) {
	bz := k.store(ctx).Get(poolByDenomKey(a, b))
	if len(bz) == 0 {
		return ammtypes.Pool{}, false
	}
	id := u64FromBytes(bz)
	return k.GetPool(ctx, id)
}

// GetAllPools returns every pool, sorted ascending by ID for deterministic export.
func (k Keeper) GetAllPools(ctx sdk.Context) []ammtypes.Pool {
	st := k.store(ctx)
	iter := storetypes.KVStorePrefixIterator(st, ammtypes.PoolPrefix)
	defer iter.Close()
	var pools []ammtypes.Pool
	for ; iter.Valid(); iter.Next() {
		var p ammtypes.Pool
		if err := json.Unmarshal(iter.Value(), &p); err != nil {
			continue
		}
		pools = append(pools, p)
	}
	sort.Slice(pools, func(i, j int) bool { return pools[i].ID < pools[j].ID })
	return pools
}

func (k Keeper) nextPoolID(ctx sdk.Context) uint64 {
	st := k.store(ctx)
	bz := st.Get(ammtypes.NextPoolIDKey)
	if len(bz) == 0 {
		return 1
	}
	return u64FromBytes(bz)
}

func (k Keeper) setNextPoolID(ctx sdk.Context, id uint64) {
	k.store(ctx).Set(ammtypes.NextPoolIDKey, u64Bytes(id))
}

// ----- LP balance bookkeeping -----

// GetLPBalance returns a holder's LP balance for a pool.
func (k Keeper) GetLPBalance(ctx sdk.Context, poolID uint64, holder sdk.AccAddress) math.Int {
	bz := k.store(ctx).Get(lpBalanceKey(poolID, holder))
	if len(bz) == 0 {
		return math.ZeroInt()
	}
	var v math.Int
	if err := v.Unmarshal(bz); err != nil {
		return math.ZeroInt()
	}
	return v
}

// GetLPSupply returns the total LP token supply for a pool — equivalent to
// pool.LPSupply but read directly from storage to avoid a stale snapshot.
func (k Keeper) GetLPSupply(ctx sdk.Context, poolID uint64) math.Int {
	p, ok := k.GetPool(ctx, poolID)
	if !ok {
		return math.ZeroInt()
	}
	return p.LPSupply
}

func (k Keeper) addLPBalance(ctx sdk.Context, poolID uint64, holder sdk.AccAddress, amt math.Int) error {
	if amt.IsNil() || amt.IsZero() {
		return nil
	}
	cur := k.GetLPBalance(ctx, poolID, holder)
	next := cur.Add(amt)
	bz, err := next.Marshal()
	if err != nil {
		return err
	}
	k.store(ctx).Set(lpBalanceKey(poolID, holder), bz)
	return nil
}

func (k Keeper) subLPBalance(ctx sdk.Context, poolID uint64, holder sdk.AccAddress, amt math.Int) error {
	cur := k.GetLPBalance(ctx, poolID, holder)
	if cur.LT(amt) {
		return ammtypes.ErrInsufficientLiquidity
	}
	next := cur.Sub(amt)
	st := k.store(ctx)
	if next.IsZero() {
		st.Delete(lpBalanceKey(poolID, holder))
		return nil
	}
	bz, err := next.Marshal()
	if err != nil {
		return err
	}
	st.Set(lpBalanceKey(poolID, holder), bz)
	return nil
}

// ----- Pause / resume -----

// PausePool gates further state-mutating ops on a pool.
func (k Keeper) PausePool(ctx sdk.Context, msg ammtypes.MsgPausePool) error {
	p, ok := k.GetPool(ctx, msg.PoolID)
	if !ok {
		return ammtypes.ErrPoolNotFound
	}
	p.Status = ammtypes.PoolStatusPaused
	if err := k.writePool(ctx, p); err != nil {
		return err
	}
	k.store(ctx).Set(pausedPoolKey(p.ID), []byte{1})
	ctx.EventManager().EmitEvent(sdk.NewEvent(
		ammtypes.EventTypePoolPaused,
		sdk.NewAttribute(ammtypes.AttrKeyPoolID, fmt.Sprintf("%d", p.ID)),
		sdk.NewAttribute(ammtypes.AttrKeyAuthority, msg.Authority),
		sdk.NewAttribute(ammtypes.AttrKeyReason, msg.Reason),
	))
	return nil
}

// ResumePool clears the paused flag.
func (k Keeper) ResumePool(ctx sdk.Context, msg ammtypes.MsgResumePool) error {
	p, ok := k.GetPool(ctx, msg.PoolID)
	if !ok {
		return ammtypes.ErrPoolNotFound
	}
	p.Status = ammtypes.PoolStatusActive
	if err := k.writePool(ctx, p); err != nil {
		return err
	}
	k.store(ctx).Delete(pausedPoolKey(p.ID))
	ctx.EventManager().EmitEvent(sdk.NewEvent(
		ammtypes.EventTypePoolResumed,
		sdk.NewAttribute(ammtypes.AttrKeyPoolID, fmt.Sprintf("%d", p.ID)),
		sdk.NewAttribute(ammtypes.AttrKeyAuthority, msg.Authority),
	))
	return nil
}

// ----- Quotes (read-only, no state mutation) -----

// QuoteExactIn returns (amountOut, feePaid) for a given amountIn into pool poolID.
// Pure function of pool state; safe to call from queries and the cross-VM router.
// Dispatches on pool type: constant-product or stable-swap. From the v3.2.2
// plan height it is exactly SwapExactIn's pricing, impact cap included.
func (k Keeper) QuoteExactIn(ctx sdk.Context, poolID uint64, denomIn string, amountIn math.Int) (math.Int, math.Int, error) {
	if swapIntegrityOn(ctx) {
		out, fee, _, err := k.QuoteExactInWithImpact(ctx, poolID, denomIn, amountIn)
		return out, fee, err
	}
	p, ok := k.GetPool(ctx, poolID)
	if !ok {
		return math.ZeroInt(), math.ZeroInt(), ammtypes.ErrPoolNotFound
	}
	params := k.GetParams(ctx)
	switch p.Type {
	case ammtypes.PoolTypeConstantProduct:
		return computeCPSwapOut(p, denomIn, amountIn, params.SwapFeeBps)
	case ammtypes.PoolTypeStableSwap:
		return computeStableSwapOut(p, denomIn, amountIn, params.SwapFeeBps)
	default:
		return math.ZeroInt(), math.ZeroInt(), ammtypes.ErrInvalidPoolType
	}
}

// QuoteExactOut returns (amountIn, feePaid) needed to extract amountOut.
// From the v3.2.2 plan height it prices both pool types exactly as
// SwapExactOut does (the StableSwap inverse included) and refuses what the
// impact cap would refuse. Below it, StableSwap pools answer ErrNotImplemented
// as they always did.
func (k Keeper) QuoteExactOut(ctx sdk.Context, poolID uint64, denomOut string, amountOut math.Int) (math.Int, math.Int, error) {
	if swapIntegrityOn(ctx) {
		in, fee, _, err := k.QuoteExactOutWithImpact(ctx, poolID, denomOut, amountOut)
		return in, fee, err
	}
	p, ok := k.GetPool(ctx, poolID)
	if !ok {
		return math.ZeroInt(), math.ZeroInt(), ammtypes.ErrPoolNotFound
	}
	if p.Type != ammtypes.PoolTypeConstantProduct {
		return math.ZeroInt(), math.ZeroInt(), ammtypes.ErrNotImplemented
	}
	params := k.GetParams(ctx)
	in, fee, err := computeCPSwapIn(p, denomOut, amountOut, params.SwapFeeBps)
	if err != nil {
		return math.ZeroInt(), math.ZeroInt(), err
	}
	return in, fee, nil
}

// ----- EndBlocker: recompute weighted-average prices -----

// EndBlock recomputes a TWAP-like weighted average price for every active
// pool. The math is a 99/1 EMA: new = 0.99 * prev + 0.01 * spot. With
// integer math: new_scaled = (prev_scaled * 99 + spot_scaled) / 100.
//
// "Spot" is ReserveB / ReserveA expressed as a sdkmath.LegacyDec.
//
// From the amm-endblock-bound switch at most MaxPoolsPerEndBlock pools are
// refreshed per block (endBlockBounded); below it, every pool, every block.
func (k Keeper) EndBlock(ctx sdk.Context) error {
	if endBlockBoundOn(ctx) {
		return k.endBlockBounded(ctx)
	}
	st := k.store(ctx)
	iter := storetypes.KVStorePrefixIterator(st, ammtypes.PoolPrefix)
	defer iter.Close()
	guard := wapRangeGuardOn(ctx)
	for ; iter.Valid(); iter.Next() {
		k.refreshPool(ctx, st, iter.Value(), guard)
	}
	return nil
}

// refreshPool runs one pool's EWMA step. From amm-wap-range-guard the step is
// range-checked and runs under a recover (see refreshPoolWAPGuarded); below it
// it is the historical step, which a decimal overflow turns into a panic.
func (k Keeper) refreshPool(ctx sdk.Context, st storetypes.KVStore, bz []byte, guard bool) {
	if !guard {
		refreshPoolWAP(st, bz, false)
		return
	}
	k.refreshPoolWAPGuarded(ctx, st, bz)
}

// refreshPoolWAP applies one EWMA step to the pool stored as bz and writes it
// back when the value changed. With guard set (amm-wap-range-guard) a pool
// whose reserves, spot price or average lie outside the range the decimal
// math can carry is left as it is (wapInRange).
func refreshPoolWAP(st storetypes.KVStore, bz []byte, guard bool) {
	var p ammtypes.Pool
	if err := json.Unmarshal(bz, &p); err != nil {
		return
	}
	if p.Status != ammtypes.PoolStatusActive {
		return
	}
	if p.ReserveA.IsZero() || p.ReserveB.IsZero() {
		return
	}
	if guard && !wapInRange(p) {
		return
	}
	spot := math.LegacyNewDecFromInt(p.ReserveB).Quo(math.LegacyNewDecFromInt(p.ReserveA))
	var next math.LegacyDec
	if p.WeightedAvgPrice.IsNil() || p.WeightedAvgPrice.IsZero() {
		next = spot
	} else {
		ninetyNine := p.WeightedAvgPrice.Mul(math.LegacyNewDec(99))
		next = ninetyNine.Add(spot).Quo(math.LegacyNewDec(100))
	}
	if next.Equal(p.WeightedAvgPrice) {
		return
	}
	p.WeightedAvgPrice = next
	out, err := json.Marshal(p)
	if err != nil {
		return
	}
	st.Set(poolKey(p.ID), out)
}

// ----- Genesis -----

// InitGenesis loads the AMM module state. The state is validated first:
// InitChain does not run ValidateGenesis on its own, and a malformed file would
// otherwise load LP balances under wrong keys or flag pools that do not exist.
func (k Keeper) InitGenesis(ctx sdk.Context, gs ammtypes.GenesisState) {
	if err := gs.Validate(); err != nil {
		panic(fmt.Sprintf("amm: invalid genesis state: %v", err))
	}
	if err := k.SetParams(ctx, gs.Params); err != nil {
		panic(fmt.Sprintf("amm: failed to set params: %v", err))
	}
	for _, p := range gs.Pools {
		if err := k.writePool(ctx, p); err != nil {
			panic(fmt.Sprintf("amm: failed to write pool %d: %v", p.ID, err))
		}
	}
	for _, b := range gs.LPBalances {
		holder, err := sdk.AccAddressFromBech32(b.Holder)
		if err != nil {
			panic(fmt.Sprintf("amm: invalid holder addr in genesis: %v", err))
		}
		if err := k.addLPBalance(ctx, b.PoolID, holder, b.Amount); err != nil {
			panic(fmt.Sprintf("amm: failed to add lp balance: %v", err))
		}
	}
	if gs.NextPoolID == 0 {
		k.setNextPoolID(ctx, 1)
	} else {
		k.setNextPoolID(ctx, gs.NextPoolID)
	}
	for _, id := range gs.PausedPools {
		k.store(ctx).Set(pausedPoolKey(id), []byte{1})
	}
}

// ExportGenesis dumps the AMM module state for export. It runs only under
// `qorechaind export`, never in a block, so it is strict: an entry it cannot
// decode panics with its key rather than being dropped from the file, and the
// result must pass GenesisState.Validate before it is returned.
func (k Keeper) ExportGenesis(ctx sdk.Context) *ammtypes.GenesisState {
	gs := &ammtypes.GenesisState{
		Params:     k.GetParams(ctx),
		Pools:      k.exportPools(ctx),
		NextPoolID: k.nextPoolID(ctx),
	}

	// LP balances. The prefix store strips LPBalancePrefix, so each key is
	// poolID(8) + holder address bytes.
	lpStore := prefix.NewStore(k.store(ctx), ammtypes.LPBalancePrefix)
	iter := lpStore.Iterator(nil, nil)
	defer iter.Close()
	for ; iter.Valid(); iter.Next() {
		key := iter.Key()
		if len(key) <= 8 {
			panic(fmt.Sprintf("amm export: malformed lp balance key %x", key))
		}
		poolID := binary.BigEndian.Uint64(key[:8])
		addrBytes := key[8:]
		var amount math.Int
		if err := amount.Unmarshal(iter.Value()); err != nil {
			panic(fmt.Sprintf("amm export: lp balance %x: %v", key, err))
		}
		gs.LPBalances = append(gs.LPBalances, ammtypes.LPBalance{
			PoolID: poolID,
			Holder: sdk.AccAddress(addrBytes).String(),
			Amount: amount,
		})
	}
	// Sort balances for deterministic export.
	sort.Slice(gs.LPBalances, func(i, j int) bool {
		if gs.LPBalances[i].PoolID != gs.LPBalances[j].PoolID {
			return gs.LPBalances[i].PoolID < gs.LPBalances[j].PoolID
		}
		return bytes.Compare([]byte(gs.LPBalances[i].Holder), []byte(gs.LPBalances[j].Holder)) < 0
	})

	// Paused pool IDs. The prefix store leaves exactly the 8-byte pool ID.
	pausedStore := prefix.NewStore(k.store(ctx), ammtypes.PausedPoolPrefix)
	pIter := pausedStore.Iterator(nil, nil)
	defer pIter.Close()
	for ; pIter.Valid(); pIter.Next() {
		key := pIter.Key()
		if len(key) != 8 {
			panic(fmt.Sprintf("amm export: malformed paused pool key %x", key))
		}
		gs.PausedPools = append(gs.PausedPools, binary.BigEndian.Uint64(key))
	}
	sort.Slice(gs.PausedPools, func(i, j int) bool { return gs.PausedPools[i] < gs.PausedPools[j] })

	if err := gs.Validate(); err != nil {
		panic(fmt.Sprintf("amm export: exported state does not validate: %v", err))
	}
	return gs
}

// exportPools is GetAllPools for the export path: a pool record that does not
// decode panics with its key instead of being skipped.
func (k Keeper) exportPools(ctx sdk.Context) []ammtypes.Pool {
	iter := storetypes.KVStorePrefixIterator(k.store(ctx), ammtypes.PoolPrefix)
	defer iter.Close()
	pools := []ammtypes.Pool{}
	for ; iter.Valid(); iter.Next() {
		var p ammtypes.Pool
		if err := json.Unmarshal(iter.Value(), &p); err != nil {
			panic(fmt.Sprintf("amm export: pool record %x: %v", iter.Key(), err))
		}
		pools = append(pools, p)
	}
	sort.Slice(pools, func(i, j int) bool { return pools[i].ID < pools[j].ID })
	return pools
}

// ----- AI advisory hook -----

// SuggestRoute returns an empty suggestion. The proprietary keeper does not
// hold a reference to the rlconsensus keeper directly to keep the cross-
// keeper dependency surface minimal; route suggestions are populated by a
// dedicated query handler that the rlconsensus keeper registers.
func (k Keeper) SuggestRoute(_ sdk.Context, _, _ string, _ math.Int) ammtypes.RouteSuggestion {
	return ammtypes.RouteSuggestion{}
}
