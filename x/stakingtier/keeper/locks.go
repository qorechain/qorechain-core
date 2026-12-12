package keeper

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	burntypes "github.com/qorechain/qorechain-core/x/burn/types"
	"github.com/qorechain/qorechain-core/x/stakingtier/types"
)

// isOpen reports whether a lock still restricts its delegation: not released
// and not past its end. A lock past its end that the end blocker has not yet
// released (it runs after the transactions of the block) already binds
// nothing.
func isOpen(l types.Lock, now int64) bool {
	return !l.Released && l.EndTime > now
}

// effectiveShares caps the given locks, all on one delegation and in id
// order, at the delegation's shares: the oldest lock is served first. A lock
// covers what the delegation still holds, never more. Returns one entry per
// lock.
func effectiveShares(locks []types.Lock, delegationShares math.LegacyDec) []math.LegacyDec {
	remaining := delegationShares
	if remaining.IsNil() || remaining.IsNegative() {
		remaining = math.LegacyZeroDec()
	}
	out := make([]math.LegacyDec, len(locks))
	for i, l := range locks {
		eff := l.Shares
		if eff.GT(remaining) {
			eff = remaining
		}
		out[i] = eff
		remaining = remaining.Sub(eff)
	}
	return out
}

// settlementShares is the share each lock of one delegation (in id order)
// accrues on in a settlement at now (stakingtier-expired-lock-own-shares). The
// locks still open share the delegation's current shares, oldest first, as
// effectiveShares does. A lock that is no longer open (released, or past its
// end) only accrues for the part of the period up to its end, and for all of
// that time its shares were locked, so it accrues on its own shares: once it
// expired the holder could unbond what it had freed, and that must not take
// the shares the open locks still hold, nor its own last part.
func settlementShares(locks []types.Lock, delegationShares math.LegacyDec, now int64) []math.LegacyDec {
	out := make([]math.LegacyDec, len(locks))
	var open []types.Lock
	var openIdx []int
	for i, l := range locks {
		if isOpen(l, now) {
			open = append(open, l)
			openIdx = append(openIdx, i)
			continue
		}
		out[i] = l.Shares
		if out[i].IsNil() || out[i].IsNegative() {
			out[i] = math.LegacyZeroDec()
		}
	}
	for j, e := range effectiveShares(open, delegationShares) {
		out[openIdx[j]] = e
	}
	return out
}

// openLocksOn returns a delegator's open locks on one validator, in id order.
func (k Keeper) openLocksOn(ctx sdk.Context, del sdk.AccAddress, val string, now int64) []types.Lock {
	var out []types.Lock
	canon := canonicalOn(ctx)
	if canon {
		val = canonicalVal(val)
	}
	for _, l := range k.LocksOf(ctx, del) {
		lv := l.Validator
		if canon {
			lv = canonicalVal(lv)
		}
		if lv == val && isOpen(l, now) {
			out = append(out, l)
		}
	}
	return out
}

// lockedShares is the part of a delegation its open locks hold.
func lockedShares(locks []types.Lock, delegationShares math.LegacyDec) math.LegacyDec {
	sum := math.LegacyZeroDec()
	for _, e := range effectiveShares(locks, delegationShares) {
		sum = sum.Add(e)
	}
	return sum
}

// CheckStakingMsg refuses a MsgUndelegate or MsgBeginRedelegate that would
// take locked stake out of a delegation. It is called from the staking
// message server (deps/patches/cosmos-sdk/0002, through the application's
// admission gate), so it holds for every dispatch path: a transaction, authz
// MsgExec, x/group, a contract, a precompile, governance. Below the switch it
// returns at once without reading anything.
//
// Anything the staking handler itself would refuse (malformed addresses, no
// delegation, more than the delegation holds) passes here and is refused
// there with its usual error.
func (k Keeper) CheckStakingMsg(ctx sdk.Context, msg sdk.Msg) error {
	if !featureOn(ctx) {
		return nil
	}
	return k.checkLockedStake(ctx, msg, ctx.BlockTime().Unix(), false)
}

// MempoolLockGrace is how far past the CheckTx block time a lock must still
// run for the mempool to refuse a message on its account. CheckTx sees the
// time of the last committed block, the message executes in a later one; a
// lock that ends in between binds nothing at execution.
const MempoolLockGrace = 10 * time.Minute

// MempoolCheckStakingMsg is CheckStakingMsg as the mempool applies it, so a
// wallet does not pay the fee for a transaction that is certain to fail with
// ErrLockedStake. It never refuses what execution would admit from the same
// committed state:
//   - a lock counts only if it still runs MempoolLockGrace past the block
//     time, so one that ends before the message executes is ignored;
//   - the amount must exceed the free part by more than 1 uqor, which covers
//     the exchange-rate rounding other undelegations in the block can cause.
//
// Node-local: called in CheckTx only, it changes no state and no consensus
// rule. The caller decides which messages of a transaction see the committed
// state unchanged (app/ante_stakingtier_mempool.go).
func (k Keeper) MempoolCheckStakingMsg(ctx sdk.Context, msg sdk.Msg) error {
	if !featureOn(ctx) {
		return nil
	}
	return k.checkLockedStake(ctx, msg, ctx.BlockTime().Add(MempoolLockGrace).Unix(), true)
}

// checkLockedStake is the lock rule at time now. withSlack lets the amount
// exceed the free part by up to 1 uqor (the mempool form); without it the rule
// is exactly the one blocks have executed since the staking tiers switch.
func (k Keeper) checkLockedStake(ctx sdk.Context, msg sdk.Msg, now int64, withSlack bool) error {
	var delegator, validator string
	var amount sdk.Coin
	switch m := msg.(type) {
	case *stakingtypes.MsgUndelegate:
		delegator, validator, amount = m.DelegatorAddress, m.ValidatorAddress, m.Amount
	case *stakingtypes.MsgBeginRedelegate:
		delegator, validator, amount = m.DelegatorAddress, m.ValidatorSrcAddress, m.Amount
	default:
		return nil
	}
	delAddr, err := sdk.AccAddressFromBech32(delegator)
	if err != nil {
		return nil
	}
	valAddr, err := sdk.ValAddressFromBech32(validator)
	if err != nil {
		return nil
	}
	locks := k.openLocksOn(ctx, delAddr, validator, now)
	if len(locks) == 0 {
		return nil
	}
	val, err := k.staking.GetValidator(ctx, valAddr)
	if err != nil {
		return nil
	}
	del, err := k.staking.GetDelegation(ctx, delAddr, valAddr)
	if err != nil {
		return nil
	}
	locked := lockedShares(locks, del.Shares)
	if !locked.IsPositive() || amount.Amount.IsNil() || !amount.Amount.IsPositive() {
		return nil
	}
	moving, err := val.SharesFromTokens(amount.Amount)
	if err != nil {
		return nil
	}
	free := del.Shares.Sub(locked)
	if moving.LTE(free) {
		return nil
	}
	if withSlack {
		slack, err := val.SharesFromTokens(math.OneInt())
		if err != nil || moving.LTE(free.Add(slack)) {
			return nil
		}
	}
	freeTokens := math.ZeroInt()
	if free.IsPositive() {
		freeTokens = val.TokensFromShares(free).TruncateInt()
	}
	until := locks[0].EndTime
	for _, l := range locks {
		if l.EndTime > until {
			until = l.EndTime
		}
	}
	return types.ErrLockedStake.Wrapf(
		"%s uqor of this delegation is locked (until %s at the latest); at most %s uqor can be "+
			"undelegated or redelegated now. A lock can be ended early with MsgUnlockEarly, which "+
			"forfeits its unpaid bonus and burns the early-unlock penalty",
		val.TokensFromShares(locked).TruncateInt(), time.Unix(until, 0).UTC().Format(time.RFC3339), freeTokens)
}

// LockDelegation commits amount of the delegator's delegation to validator for
// months. Only the part of the delegation not already locked can be locked.
func (k Keeper) LockDelegation(ctx sdk.Context, msg *types.MsgLockDelegation) (types.Lock, error) {
	if !featureOn(ctx) {
		return types.Lock{}, types.ErrFeatureNotActive
	}
	if err := msg.ValidateBasic(); err != nil {
		return types.Lock{}, err
	}
	// From canonical-message-addresses the lock records the canonical
	// delegator and validator, whatever letter case the message used.
	if canonicalOn(ctx) {
		m := *msg
		m.Delegator, m.Validator = canonicalAccStr(msg.Delegator), canonicalVal(msg.Validator)
		msg = &m
	}
	params := k.GetParams(ctx)
	if !params.Enabled {
		return types.Lock{}, types.ErrDisabled
	}
	tierBps, ok := params.TierBonus(msg.Months)
	if !ok {
		return types.Lock{}, types.ErrInvalidTerm.Wrapf("a %d month lock is not offered", msg.Months)
	}
	if min := params.MinLock(); msg.Amount.LT(min) {
		return types.Lock{}, types.ErrInvalidAmount.Wrapf(
			"a lock must cover at least %s uqor (min_lock_amount), asked to lock %s uqor", min, msg.Amount)
	}
	delAddr, _ := sdk.AccAddressFromBech32(msg.Delegator)
	valAddr, _ := sdk.ValAddressFromBech32(msg.Validator)
	now := ctx.BlockTime().Unix()

	open := 0
	for _, l := range k.LocksOf(ctx, delAddr) {
		if !l.Released {
			open++
		}
	}
	if open >= types.MaxLocksPerDelegator {
		return types.Lock{}, types.ErrTooManyLocks.Wrapf("a delegator holds at most %d open locks", types.MaxLocksPerDelegator)
	}

	val, err := k.staking.GetValidator(ctx, valAddr)
	if err != nil {
		return types.Lock{}, types.ErrInsufficientUnlocked.Wrapf("validator %s: %v", msg.Validator, err)
	}
	del, err := k.staking.GetDelegation(ctx, delAddr, valAddr)
	if err != nil {
		return types.Lock{}, types.ErrInsufficientUnlocked.Wrapf("no delegation from %s to %s", msg.Delegator, msg.Validator)
	}
	shares, err := val.SharesFromTokens(msg.Amount)
	if err != nil || !shares.IsPositive() {
		return types.Lock{}, types.ErrInvalidAmount.Wrapf("%s uqor is no share of validator %s", msg.Amount, msg.Validator)
	}
	free := del.Shares.Sub(lockedShares(k.openLocksOn(ctx, delAddr, msg.Validator, now), del.Shares))
	if shares.GT(free) {
		freeTokens := math.ZeroInt()
		if free.IsPositive() {
			freeTokens = val.TokensFromShares(free).TruncateInt()
		}
		return types.Lock{}, types.ErrInsufficientUnlocked.Wrapf("asked to lock %s uqor, %s uqor of the delegation is unlocked",
			msg.Amount, freeTokens)
	}

	start := ctx.BlockTime().UTC()
	lock := types.Lock{
		ID:           k.nextLockID(ctx),
		Delegator:    msg.Delegator,
		Validator:    msg.Validator,
		Shares:       shares,
		Months:       msg.Months,
		TierBonusBps: tierBps,
		StartHeight:  ctx.BlockHeight(),
		StartTime:    start.Unix(),
		EndTime:      lockEnd(ctx, start, msg.Months).Unix(),
		Accrued:      math.ZeroInt(),
	}
	if err := k.insertLock(ctx, lock); err != nil {
		return types.Lock{}, err
	}
	k.setNextLockID(ctx, lock.ID+1)
	pool := k.GetPool(ctx)
	pool.LockCount++
	if err := k.setPool(ctx, pool); err != nil {
		return types.Lock{}, err
	}

	ctx.EventManager().EmitEvent(sdk.NewEvent(types.EventTypeLockCreated,
		sdk.NewAttribute(types.AttributeKeyLockID, strconv.FormatUint(lock.ID, 10)),
		sdk.NewAttribute(types.AttributeKeyDelegator, lock.Delegator),
		sdk.NewAttribute(types.AttributeKeyValidator, lock.Validator),
		sdk.NewAttribute(types.AttributeKeyAmount, msg.Amount.String()),
		sdk.NewAttribute(types.AttributeKeyMonths, strconv.FormatUint(uint64(lock.Months), 10)),
		sdk.NewAttribute(types.AttributeKeyEndTime, strconv.FormatInt(lock.EndTime, 10)),
	))
	return lock, nil
}

// UnlockEarly ends an open lock before its end. The lock's unpaid bonus is
// forfeited (it stays in the module account as surplus, which funds the next
// settlement before anything is minted), and early_unlock_penalty_bps of the
// stake the lock covers is unbonded from the delegation and burned through
// x/burn under staking_tier_penalty. The rest stays delegated, unlocked.
//
// The penalty is taken from the stake the way a slash is, by unbonding shares
// from the delegation without an unbonding period: it is a forfeit, not a
// withdrawal. If the delegation is the validator operator's self-bond, the
// staking module jails the validator when that leaves the self-delegation
// under its MinSelfDelegation. That minimum is 1 uqor on mainnet validators,
// not the 100,000 QOR operating floor, and the penalty does not pass the
// staking message server where the floor is enforced for MsgUndelegate and
// MsgBeginRedelegate; so from stakingtier-unlock-early-self-bond-floor on, an
// early unlock that would leave the operator's self-bond above zero but under
// the floor is refused, before anything is changed.
func (k Keeper) UnlockEarly(ctx sdk.Context, msg *types.MsgUnlockEarly) (penalty, forfeited math.Int, err error) {
	penalty, forfeited = math.ZeroInt(), math.ZeroInt()
	if !featureOn(ctx) {
		return penalty, forfeited, types.ErrFeatureNotActive
	}
	if err := msg.ValidateBasic(); err != nil {
		return penalty, forfeited, err
	}
	lock, ok := k.GetLock(ctx, msg.LockId)
	if !ok {
		return penalty, forfeited, types.ErrLockNotFound.Wrapf("lock %d", msg.LockId)
	}
	owner, sender := lock.Delegator, msg.Delegator
	if canonicalOn(ctx) {
		owner, sender = canonicalAccStr(owner), canonicalAccStr(sender)
	}
	if owner != sender {
		return penalty, forfeited, types.ErrNotLockOwner.Wrapf("lock %d", msg.LockId)
	}
	now := ctx.BlockTime().Unix()
	if !isOpen(lock, now) {
		return penalty, forfeited, types.ErrLockExpired.Wrapf("lock %d ended at %d; it is released without penalty", lock.ID, lock.EndTime)
	}
	params := k.GetParams(ctx)
	delAddr, err := sdk.AccAddressFromBech32(lock.Delegator)
	if err != nil {
		return penalty, forfeited, err
	}
	valAddr, err := sdk.ValAddressFromBech32(lock.Validator)
	if err != nil {
		return penalty, forfeited, err
	}

	// What the lock covers today, after any slash.
	covered := math.ZeroInt()
	val, verr := k.staking.GetValidator(ctx, valAddr)
	del, derr := k.staking.GetDelegation(ctx, delAddr, valAddr)
	if verr == nil && derr == nil {
		locks := k.openLocksOn(ctx, delAddr, lock.Validator, now)
		eff := effectiveShares(locks, del.Shares)
		for i, l := range locks {
			if l.ID == lock.ID {
				covered = val.TokensFromShares(eff[i]).TruncateInt()
			}
		}
	}

	want := covered.MulRaw(int64(params.EarlyUnlockPenaltyBps)).QuoRaw(types.BasisPoints)
	if want.IsPositive() && verr == nil && derr == nil {
		if err := refuseSelfBondUnderFloor(ctx, delAddr, valAddr, val, del, want); err != nil {
			return penalty, forfeited, err
		}
	}

	pool := k.GetPool(ctx)
	forfeited = lock.Accrued
	pool.Outstanding = pool.Outstanding.Sub(forfeited)
	pool.TotalForfeited = pool.TotalForfeited.Add(forfeited)
	pool.LockCount--
	k.removeLock(ctx, lock)

	if want.IsPositive() {
		burned, err := k.takePenalty(ctx, delAddr, valAddr, val, del, want)
		if err != nil {
			return math.ZeroInt(), math.ZeroInt(), fmt.Errorf("early-unlock penalty: %w", err)
		}
		penalty = burned
		pool.TotalPenaltyBurned = pool.TotalPenaltyBurned.Add(burned)
	}
	if err := k.setPool(ctx, pool); err != nil {
		return math.ZeroInt(), math.ZeroInt(), err
	}

	ctx.EventManager().EmitEvent(sdk.NewEvent(types.EventTypeLockUnlockEarly,
		sdk.NewAttribute(types.AttributeKeyLockID, strconv.FormatUint(lock.ID, 10)),
		sdk.NewAttribute(types.AttributeKeyDelegator, lock.Delegator),
		sdk.NewAttribute(types.AttributeKeyValidator, lock.Validator),
		sdk.NewAttribute(types.AttributeKeyPenalty, penalty.String()),
		sdk.NewAttribute(types.AttributeKeyForfeited, forfeited.String()),
	))
	return penalty, forfeited, nil
}

// refuseSelfBondUnderFloor refuses an early-unlock penalty of tokens on the
// operator's own delegation to its own validator when it would leave that
// self-bond above zero but under the operating floor
// (stakingtier-unlock-early-self-bond-floor). The remainder is computed the
// way takePenalty unbonds: the penalty's shares, capped at the delegation's,
// come off the delegation. A remainder of zero is a full exit, which the
// staking module jails, as the admission rule allows for an undelegation.
// Any other delegation, and every block below the switch, passes.
func refuseSelfBondUnderFloor(ctx sdk.Context, delAddr sdk.AccAddress, valAddr sdk.ValAddress,
	val stakingtypes.Validator, del stakingtypes.Delegation, tokens math.Int,
) error {
	if !delAddr.Equals(sdk.AccAddress(valAddr)) {
		return nil
	}
	floor, on := unlockEarlySelfBondFloor(ctx)
	if !on || floor.IsNil() || !floor.IsPositive() {
		return nil
	}
	shares, err := val.SharesFromTokens(tokens)
	if err != nil {
		return nil // takePenalty reports it
	}
	if shares.GT(del.Shares) {
		shares = del.Shares
	}
	remaining := val.TokensFromShares(del.Shares.Sub(shares)).TruncateInt()
	if remaining.IsPositive() && remaining.LT(floor) {
		return types.ErrSelfBondFloor.Wrapf(
			"the early-unlock penalty of %s uqor would leave the validator's self-bond at %s uqor, below "+
				"the required minimum of %s uqor (100,000 QOR) that applies for as long as the validator "+
				"operates; delegate a top-up from the operator account first, or let the lock run to its end",
			tokens, remaining, floor)
	}
	return nil
}

// takePenalty unbonds tokens worth of shares from the delegation, moves the
// coins out of the staking pool that holds them into this module and burns
// them. Returns what was burned.
func (k Keeper) takePenalty(ctx sdk.Context, delAddr sdk.AccAddress, valAddr sdk.ValAddress,
	val stakingtypes.Validator, del stakingtypes.Delegation, tokens math.Int,
) (math.Int, error) {
	shares, err := val.SharesFromTokens(tokens)
	if err != nil {
		return math.ZeroInt(), err
	}
	if shares.GT(del.Shares) {
		shares = del.Shares
	}
	// The pool is the one the validator's tokens sit in before the unbond,
	// as for an undelegation.
	pool := stakingtypes.NotBondedPoolName
	if val.IsBonded() {
		pool = stakingtypes.BondedPoolName
	}
	amount, err := k.staking.Unbond(ctx, delAddr, valAddr, shares)
	if err != nil {
		return math.ZeroInt(), err
	}
	if !amount.IsPositive() {
		return math.ZeroInt(), nil
	}
	coins := sdk.NewCoins(sdk.NewCoin(k.bondDenom(ctx), amount))
	if err := k.bank.SendCoinsFromModuleToModule(ctx, pool, types.ModuleName, coins); err != nil {
		return math.ZeroInt(), err
	}
	if err := k.burnPenalty(ctx, amount, coins); err != nil {
		return math.ZeroInt(), err
	}
	return amount, nil
}

// burnPenalty burns through x/burn, recorded under staking_tier_penalty. If
// x/burn refuses (its burns are disabled by governance), the module burns the
// coins itself with its burner permission; the pool records the burn either
// way.
func (k Keeper) burnPenalty(ctx sdk.Context, amount math.Int, coins sdk.Coins) error {
	if k.burn != nil {
		cacheCtx, write := ctx.CacheContext()
		err := k.bank.SendCoinsFromModuleToModule(cacheCtx, types.ModuleName, burntypes.ModuleName, coins)
		if err == nil {
			err = k.burn.BurnFromSource(cacheCtx, burntypes.BurnSourceStakingTierPenalty, amount, "")
		}
		if err == nil {
			write()
			return nil
		}
		k.logger.Info("stakingtier: x/burn refused the penalty, burning it here", "error", err)
	}
	return k.bank.BurnCoins(ctx, types.ModuleName, coins)
}

// ReleaseExpired releases the locks whose end has come. It reads only the
// expiry queue entries due at or before the block time, so its cost is the
// number of locks expiring, not the number of locks. A lock whose last period
// is already settled is finalised at once (its bonus moves to the holder's
// claimable balance); otherwise it is marked released and the next settlement
// credits its last period and finalises it.
func (k Keeper) ReleaseExpired(ctx sdk.Context) error {
	if !featureOn(ctx) {
		return nil
	}
	now := ctx.BlockTime().Unix()
	store := ctx.KVStore(k.storeKey)
	it := store.Iterator(types.ExpiryQueuePrefix, types.ExpiryQueueEnd(now))
	var keys [][]byte
	for ; it.Valid(); it.Next() {
		keys = append(keys, append([]byte{}, it.Key()...))
	}
	it.Close()
	if len(keys) == 0 {
		return nil
	}
	pool := k.GetPool(ctx)
	for _, key := range keys {
		store.Delete(key)
		id := types.ParseU64(key[len(types.ExpiryQueuePrefix)+8:])
		lock, ok := k.GetLock(ctx, id)
		if !ok || lock.Released {
			continue
		}
		pool.LockCount--
		if pool.LastSettleTime >= lock.EndTime {
			k.finalize(ctx, lock)
		} else {
			lock.Released = true
			if err := k.setLock(ctx, lock); err != nil {
				return err
			}
		}
		ctx.EventManager().EmitEvent(sdk.NewEvent(types.EventTypeLockReleased,
			sdk.NewAttribute(types.AttributeKeyLockID, strconv.FormatUint(lock.ID, 10)),
			sdk.NewAttribute(types.AttributeKeyDelegator, lock.Delegator),
			sdk.NewAttribute(types.AttributeKeyValidator, lock.Validator),
		))
	}
	return k.setPool(ctx, pool)
}

// finalize removes a lock whose bonus is fully settled, moving what it accrued
// to the holder's claimable balance. Outstanding does not change: the credit
// only moves.
func (k Keeper) finalize(ctx sdk.Context, lock types.Lock) {
	if del, err := sdk.AccAddressFromBech32(lock.Delegator); err == nil {
		k.addClaimable(ctx, del, lock.Accrued)
	}
	k.removeLock(ctx, lock)
}

// CanonicalizeLockAddresses is the v3.2.9 upgrade step of
// canonical-message-addresses for x/stakingtier: every stored lock whose
// delegator or validator string is not canonical is rewritten in the canonical
// form (its key is its id; the delegator index and expiry queue are keyed by
// bytes and id, so nothing else moves). Locks of one delegation that were split
// by letter case are then grouped again, and their effective shares are
// bounded by the delegation as for any other locks. Idempotent; never fails.
// Returns how many locks were rewritten.
func (k Keeper) CanonicalizeLockAddresses(ctx sdk.Context) int {
	store := ctx.KVStore(k.storeKey)
	var locks []types.Lock
	it := storetypes.KVStorePrefixIterator(store, types.LockPrefix)
	for ; it.Valid(); it.Next() {
		var l types.Lock
		if err := json.Unmarshal(it.Value(), &l); err != nil {
			continue
		}
		locks = append(locks, l)
	}
	it.Close()
	n := 0
	for _, l := range locks {
		d, v := canonicalAccStr(l.Delegator), canonicalVal(l.Validator)
		if d == l.Delegator && v == l.Validator {
			continue
		}
		from := l.Delegator + "/" + l.Validator
		l.Delegator, l.Validator = d, v
		if err := k.setLock(ctx, l); err != nil {
			continue
		}
		ctx.EventManager().EmitEvent(sdk.NewEvent("stakingtier_lock_address_canonicalised",
			sdk.NewAttribute("lock_id", fmt.Sprintf("%d", l.ID)),
			sdk.NewAttribute("from", from),
			sdk.NewAttribute("to", d+"/"+v)))
		n++
	}
	return n
}
