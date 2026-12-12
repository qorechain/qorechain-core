package keeper

import (
	"context"
	"encoding/json"
	"time"

	"cosmossdk.io/log"
	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	burntypes "github.com/qorechain/qorechain-core/x/burn/types"
	lightnodetypes "github.com/qorechain/qorechain-core/x/lightnode/types"
	"github.com/qorechain/qorechain-core/x/stakingtier/types"
)

// BankKeeper is the bank surface the module needs.
type BankKeeper interface {
	SendCoinsFromModuleToModule(ctx context.Context, senderModule, recipientModule string, amt sdk.Coins) error
	SendCoinsFromModuleToAccount(ctx context.Context, senderModule string, recipientAddr sdk.AccAddress, amt sdk.Coins) error
	BurnCoins(ctx context.Context, moduleName string, amounts sdk.Coins) error
	GetBalance(ctx context.Context, addr sdk.AccAddress, denom string) sdk.Coin
}

// StakingKeeper is the staking surface the module needs. *stakingkeeper.Keeper
// satisfies it.
type StakingKeeper interface {
	GetValidator(ctx context.Context, addr sdk.ValAddress) (stakingtypes.Validator, error)
	GetDelegation(ctx context.Context, delAddr sdk.AccAddress, valAddr sdk.ValAddress) (stakingtypes.Delegation, error)
	GetBondedValidatorsByPower(ctx context.Context) ([]stakingtypes.Validator, error)
	GetDelegatorDelegations(ctx context.Context, delegator sdk.AccAddress, maxRetrieve uint16) ([]stakingtypes.Delegation, error)
	TotalBondedTokens(ctx context.Context) (math.Int, error)
	BondDenom(ctx context.Context) (string, error)
	Unbond(ctx context.Context, delAddr sdk.AccAddress, valAddr sdk.ValAddress, shares math.LegacyDec) (math.Int, error)
}

// LightNodeReader is what the light node bonus reads from x/lightnode.
type LightNodeReader interface {
	GetParams(ctx sdk.Context) lightnodetypes.Params
	GetLightNode(ctx sdk.Context, address string) (lightnodetypes.LightNodeInfo, bool)
}

// LicenseReader is what the light node bonus reads from x/license.
type LicenseReader interface {
	HasActiveLicense(ctx sdk.Context, grantee, featureID string) bool
}

// BurnKeeper is the x/burn surface: the fee split (for the share of emission
// that reaches stakers) and the burn of the early-unlock penalty.
type BurnKeeper interface {
	GetParams(ctx sdk.Context) burntypes.Params
	BurnFromSource(ctx sdk.Context, source burntypes.BurnSource, amount math.Int, txHash string) error
}

// Enabled answers, per block and from chain state, whether staking tiers are
// active (protocol feature staking-tiers). Unset or false: every entry point
// refuses or returns at once, without touching the store, so blocks below the
// plan height replay byte-identically. Wired by the application.
var Enabled func(ctx sdk.Context) bool

func featureOn(ctx sdk.Context) bool { return Enabled != nil && Enabled(ctx) }

// ExpiredLockOwnSharesEnabled answers, per block and from chain state, whether
// a settlement shares a delegation among its open locks only and pays an
// expired lock on its own shares (protocol feature
// stakingtier-expired-lock-own-shares). Unset or false: every lock of the
// delegation, expired ones included, is served oldest first against the
// current shares, as before. Wired by the application.
var ExpiredLockOwnSharesEnabled func(ctx sdk.Context) bool

// BaseNetOfCommunityTaxEnabled answers, per block and from chain state,
// whether the base yield is computed net of the distribution community tax
// (protocol feature stakingtier-base-net-of-community-tax). Unset or false:
// the base is computed on the whole staker reach, as before. Wired by the
// application, with CommunityTax.
var BaseNetOfCommunityTaxEnabled func(ctx sdk.Context) bool

// CommunityTax reads x/distribution's community_tax. Wired by the
// application; unset reads as zero.
var CommunityTax func(ctx sdk.Context) math.LegacyDec

// UnlockEarlySelfBondFloor answers, per block and from chain state, the
// operating floor of a validator operator's self-bond and whether an early
// unlock must respect it (protocol feature
// stakingtier-unlock-early-self-bond-floor). Unset or false:
// an early unlock takes its penalty whatever self-bond it leaves, as before.
// Wired by the application with the floor the staking admission rule uses.
var UnlockEarlySelfBondFloor func(ctx sdk.Context) (math.Int, bool)

// LockEndClampedEnabled answers, per block and from chain state, whether a
// new lock ends with types.LockEndClamped, on the target month's last day when
// the start day does not exist in it (protocol feature
// stakingtier-lockend-clamped). Unset or false: the end is
// types.LockEnd, which rolls such a day into the following month, as before.
// The answer is read once per new lock, gas-free, and only decides the end of
// that lock; existing locks keep their stored end. Wired by the application.
var LockEndClampedEnabled func(ctx sdk.Context) bool

// lockEnd is the end of a lock of months made at start.
func lockEnd(ctx sdk.Context, start time.Time, months uint32) time.Time {
	if LockEndClampedEnabled != nil && LockEndClampedEnabled(ctx) {
		return types.LockEndClamped(start, months)
	}
	return types.LockEnd(start, months)
}

func unlockEarlySelfBondFloor(ctx sdk.Context) (math.Int, bool) {
	if UnlockEarlySelfBondFloor == nil {
		return math.Int{}, false
	}
	return UnlockEarlySelfBondFloor(ctx)
}

// CanonicalAddresses answers, per block and from chain state, whether the
// delegator and validator strings of a lock are compared and stored in their
// canonical form (protocol feature canonical-message-addresses, v3.2.9). Bech32
// also accepts an address's all-upper-case form, and before it the locks of a
// delegation were grouped by the validator string: the same stake could be
// locked twice (once per letter case) and locked stake could be undelegated by
// naming the validator in the other case. Unset or false: as before.
var CanonicalAddresses func(ctx sdk.Context) bool

func canonicalOn(ctx sdk.Context) bool { return CanonicalAddresses != nil && CanonicalAddresses(ctx) }

// canonicalVal is the canonical form of a validator operator address, or s
// when it does not parse.
func canonicalVal(s string) string {
	if v, err := sdk.ValAddressFromBech32(s); err == nil {
		return v.String()
	}
	return s
}

// canonicalAccStr is the canonical form of an account address, or s when it
// does not parse.
func canonicalAccStr(s string) string {
	if a, err := sdk.AccAddressFromBech32(s); err == nil {
		return a.String()
	}
	return s
}

// Keeper manages the stakingtier module state.
type Keeper struct {
	storeKey  storetypes.StoreKey
	bank      BankKeeper
	staking   StakingKeeper
	lightnode LightNodeReader
	license   LicenseReader
	burn      BurnKeeper
	logger    log.Logger
}

// NewKeeper creates a stakingtier keeper. storeKey is the host store (see
// types.HostStoreKey): the x/inflation store, in which every key of this
// module starts with types.KeyPrefix.
func NewKeeper(storeKey storetypes.StoreKey, bank BankKeeper, staking StakingKeeper,
	lightnode LightNodeReader, license LicenseReader, burn BurnKeeper, logger log.Logger,
) Keeper {
	return Keeper{
		storeKey:  storeKey,
		bank:      bank,
		staking:   staking,
		lightnode: lightnode,
		license:   license,
		burn:      burn,
		logger:    logger.With("module", types.ModuleName),
	}
}

// Logger returns the module logger.
func (k Keeper) Logger() log.Logger { return k.logger }

// ModuleAddress is the stakingtier module account.
func ModuleAddress() sdk.AccAddress { return authtypes.NewModuleAddress(types.ModuleName) }

func (k Keeper) bondDenom(ctx sdk.Context) string {
	if d, err := k.staking.BondDenom(ctx); err == nil && d != "" {
		return d
	}
	return "uqor"
}

func (k Keeper) getJSON(ctx sdk.Context, key []byte, v interface{}) bool {
	bz := ctx.KVStore(k.storeKey).Get(key)
	if bz == nil {
		return false
	}
	if err := json.Unmarshal(bz, v); err != nil {
		k.logger.Error("stakingtier: undecodable record", "key", string(key), "error", err)
		return false
	}
	return true
}

func (k Keeper) setJSON(ctx sdk.Context, key []byte, v interface{}) error {
	bz, err := json.Marshal(v)
	if err != nil {
		return err
	}
	ctx.KVStore(k.storeKey).Set(key, bz)
	return nil
}

// --- Params ---

// GetParams returns the stored parameters, or the defaults before any are
// stored.
func (k Keeper) GetParams(ctx sdk.Context) types.Params {
	var p types.Params
	if !k.getJSON(ctx, types.ParamsKey, &p) {
		return types.DefaultParams()
	}
	return p
}

// SetParams validates and stores the parameters.
func (k Keeper) SetParams(ctx sdk.Context, p types.Params) error {
	if err := p.Validate(); err != nil {
		return types.ErrInvalidParams.Wrap(err.Error())
	}
	return k.setJSON(ctx, types.ParamsKey, p)
}

// --- Pool ---

// GetPool returns the pool record.
func (k Keeper) GetPool(ctx sdk.Context) types.Pool {
	var p types.Pool
	if !k.getJSON(ctx, types.PoolKey, &p) {
		return types.DefaultPool()
	}
	return p.Normalized()
}

func (k Keeper) setPool(ctx sdk.Context, p types.Pool) error {
	return k.setJSON(ctx, types.PoolKey, p.Normalized())
}

// ModuleBalance is the module account's bond-denom balance.
func (k Keeper) ModuleBalance(ctx sdk.Context) math.Int {
	return k.bank.GetBalance(ctx, ModuleAddress(), k.bondDenom(ctx)).Amount
}

// Surplus is the module balance not owed to anyone: forfeits and rounding.
func (k Keeper) Surplus(ctx sdk.Context, pool types.Pool) math.Int {
	s := k.ModuleBalance(ctx).Sub(pool.Normalized().Outstanding)
	if s.IsNegative() {
		return math.ZeroInt()
	}
	return s
}

// --- Lock records ---

func (k Keeper) nextLockID(ctx sdk.Context) uint64 {
	bz := ctx.KVStore(k.storeKey).Get(types.NextLockIDKey)
	if bz == nil {
		return 1
	}
	return types.ParseU64(bz)
}

func (k Keeper) setNextLockID(ctx sdk.Context, id uint64) {
	ctx.KVStore(k.storeKey).Set(types.NextLockIDKey, types.EncodeU64(id))
}

// GetLock returns a lock by id.
func (k Keeper) GetLock(ctx sdk.Context, id uint64) (types.Lock, bool) {
	var l types.Lock
	if !k.getJSON(ctx, types.LockKey(id), &l) {
		return types.Lock{}, false
	}
	return l.Normalized(), true
}

func (k Keeper) setLock(ctx sdk.Context, l types.Lock) error {
	return k.setJSON(ctx, types.LockKey(l.ID), l.Normalized())
}

// insertLock writes a new lock with its delegator index and, for an open
// lock, its expiry queue entry.
func (k Keeper) insertLock(ctx sdk.Context, l types.Lock) error {
	del, err := sdk.AccAddressFromBech32(l.Delegator)
	if err != nil {
		return err
	}
	if err := k.setLock(ctx, l); err != nil {
		return err
	}
	store := ctx.KVStore(k.storeKey)
	store.Set(types.DelegatorIndexKey(del, l.ID), []byte{1})
	if !l.Released {
		store.Set(types.ExpiryQueueKey(l.EndTime, l.ID), []byte{1})
	}
	return nil
}

// removeLock deletes a lock, its index entry and any queue entry.
func (k Keeper) removeLock(ctx sdk.Context, l types.Lock) {
	store := ctx.KVStore(k.storeKey)
	store.Delete(types.LockKey(l.ID))
	if del, err := sdk.AccAddressFromBech32(l.Delegator); err == nil {
		store.Delete(types.DelegatorIndexKey(del, l.ID))
	}
	store.Delete(types.ExpiryQueueKey(l.EndTime, l.ID))
}

// LocksOf returns a delegator's locks in id order, released ones included.
func (k Keeper) LocksOf(ctx sdk.Context, del sdk.AccAddress) []types.Lock {
	prefix := types.DelegatorIndexPrefixFor(del)
	it := storetypes.KVStorePrefixIterator(ctx.KVStore(k.storeKey), prefix)
	var ids []uint64
	for ; it.Valid(); it.Next() {
		ids = append(ids, types.ParseU64(it.Key()[len(prefix):]))
	}
	it.Close()
	out := make([]types.Lock, 0, len(ids))
	for _, id := range ids {
		if l, ok := k.GetLock(ctx, id); ok {
			out = append(out, l)
		}
	}
	return out
}

// AllLocks returns every lock in id order.
func (k Keeper) AllLocks(ctx sdk.Context) []types.Lock {
	it := storetypes.KVStorePrefixIterator(ctx.KVStore(k.storeKey), types.LockPrefix)
	defer it.Close()
	var out []types.Lock
	for ; it.Valid(); it.Next() {
		var l types.Lock
		if err := json.Unmarshal(it.Value(), &l); err != nil {
			k.logger.Error("stakingtier: undecodable lock", "error", err)
			continue
		}
		out = append(out, l.Normalized())
	}
	return out
}

// --- Claimable ---

// GetClaimable is what addr can claim outside its open locks.
func (k Keeper) GetClaimable(ctx sdk.Context, addr sdk.AccAddress) math.Int {
	bz := ctx.KVStore(k.storeKey).Get(types.ClaimableKey(addr))
	if bz == nil {
		return math.ZeroInt()
	}
	v, ok := math.NewIntFromString(string(bz))
	if !ok {
		return math.ZeroInt()
	}
	return v
}

func (k Keeper) setClaimable(ctx sdk.Context, addr sdk.AccAddress, v math.Int) {
	store := ctx.KVStore(k.storeKey)
	if !v.IsPositive() {
		store.Delete(types.ClaimableKey(addr))
		return
	}
	store.Set(types.ClaimableKey(addr), []byte(v.String()))
}

func (k Keeper) addClaimable(ctx sdk.Context, addr sdk.AccAddress, v math.Int) {
	if !v.IsPositive() {
		return
	}
	k.setClaimable(ctx, addr, k.GetClaimable(ctx, addr).Add(v))
}

// allClaimable returns every claimable entry in key order.
func (k Keeper) allClaimable(ctx sdk.Context) []types.Claimable {
	it := storetypes.KVStorePrefixIterator(ctx.KVStore(k.storeKey), types.ClaimablePrefix)
	defer it.Close()
	var out []types.Claimable
	for ; it.Valid(); it.Next() {
		v, ok := math.NewIntFromString(string(it.Value()))
		if !ok || !v.IsPositive() {
			continue
		}
		addr := sdk.AccAddress(it.Key()[len(types.ClaimablePrefix):])
		out = append(out, types.Claimable{Address: addr.String(), Amount: v})
	}
	return out
}
