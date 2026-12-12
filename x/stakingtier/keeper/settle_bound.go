package keeper

import (
	"bytes"
	"sort"
	"strconv"

	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"github.com/qorechain/qorechain-core/x/stakingtier/types"
)

// SettleWorkBoundEnabled answers, per block and from chain state, whether an
// epoch settlement is bounded in work per block (protocol feature
// stakingtier-settle-work-bound). Unset or false: every lock is
// settled in the epoch block, as before. Wired by the application.
var SettleWorkBoundEnabled func(ctx sdk.Context) bool

func settleBoundOn(ctx sdk.Context) bool {
	return SettleWorkBoundEnabled != nil && SettleWorkBoundEnabled(ctx)
}

// MaxSettleWorkPerBlock bounds the work of a settlement in one block: locks
// read plus active validators whose self-bond is settled in phase 1, entries
// credited in phase 2. Each lock costs a JSON decode, a delegation read and
// the bonus arithmetic, none of it metered (it runs in x/inflation's begin
// blocker), and locking is open to every delegator.
//
// While the whole settlement fits the bound it runs in the epoch block exactly
// as it did before the switch, writing nothing new. Above it, it becomes a
// round (types.SettleRound) that continues in the following blocks.
const MaxSettleWorkPerBlock = 500

// settleWorkFits reports whether a single-block settlement stays within
// MaxSettleWorkPerBlock: the locks it walks (released ones included) and the
// bonded validators whose self-bond it settles. Counting reads at most
// MaxSettleWorkPerBlock+1 keys.
func (k Keeper) settleWorkFits(ctx sdk.Context, params types.Params) bool {
	work := 0
	if params.Enabled && params.ValidatorBonusBps > 0 {
		if bonded, err := k.staking.GetBondedValidatorsByPower(ctx); err == nil {
			work = len(bonded)
		}
	}
	it := storetypes.KVStorePrefixIterator(ctx.KVStore(k.storeKey), types.LockPrefix)
	defer it.Close()
	for ; it.Valid(); it.Next() {
		work++
		if work > MaxSettleWorkPerBlock {
			return false
		}
	}
	return work <= MaxSettleWorkPerBlock
}

// GetSettleRound returns the running settlement round, if any.
func (k Keeper) GetSettleRound(ctx sdk.Context) (types.SettleRound, bool) {
	var r types.SettleRound
	if !k.getJSON(ctx, types.SettleRoundKey, &r) {
		return types.SettleRound{}, false
	}
	return r.Normalized(), true
}

func (k Keeper) setSettleRound(ctx sdk.Context, r types.SettleRound) error {
	return k.setJSON(ctx, types.SettleRoundKey, r.Normalized())
}

func (k Keeper) setPending(ctx sdk.Context, key []byte, owed math.Int) {
	ctx.KVStore(k.storeKey).Set(key, []byte(owed.String()))
}

// startSettleRound begins a settlement of [from, now] that does not fit one
// block: it records the round, settles the validators' self-bond items (owed
// only) and runs the first bounded step.
func (k Keeper) startSettleRound(ctx sdk.Context, params types.Params, from, now, period int64, baseEmission math.Int,
	mintable math.Int, capped bool, mint func(ctx sdk.Context, amount math.Int) error,
) (math.Int, error) {
	r := types.SettleRound{
		Phase: types.SettlePhaseOwed, From: from, Now: now, Period: period, StartHeight: ctx.BlockHeight(),
		Enabled: params.Enabled, Base: math.LegacyZeroDec(),
		TotalOwed: math.ZeroInt(), Funded: math.ZeroInt(), ToMint: math.ZeroInt(),
	}
	budget := MaxSettleWorkPerBlock
	if params.Enabled {
		bonded, err := k.staking.TotalBondedTokens(ctx)
		if err != nil {
			bonded = math.ZeroInt()
		}
		r.Base = types.BaseAPYBps(baseEmission, bonded, k.stakerReach(ctx), period)
		items, parts := k.validatorItems(ctx, params, r.Base, period)
		for _, it := range items {
			op, err := sdk.AccAddressFromBech32(it.operator)
			if err != nil {
				continue
			}
			k.setPending(ctx, types.SettlePendingOperatorKey(op), it.owed)
			r.TotalOwed = r.TotalOwed.Add(it.owed)
		}
		for val, rate := range parts {
			r.Validators = append(r.Validators, types.ValidatorPart{Validator: val, Rate: rate})
		}
		sort.Slice(r.Validators, func(i, j int) bool { return r.Validators[i].Validator < r.Validators[j].Validator })
		budget -= len(parts)
	}
	if budget < 1 {
		budget = 1
	}
	return k.stepSettleRound(ctx, r, budget, mintable, capped, mint)
}

// ContinueEpochBonus advances a running settlement round by one bounded step.
// x/inflation calls it in every block that is not an epoch boundary (an epoch
// boundary continues the round through SettleEpochBonus), with what its cap
// still allows; it returns what it minted. Without a round, or below the
// switch, it does nothing.
func (k Keeper) ContinueEpochBonus(ctx sdk.Context, mintable math.Int, capped bool,
	mint func(ctx sdk.Context, amount math.Int) error,
) (math.Int, error) {
	if !featureOn(ctx) || !settleBoundOn(ctx) {
		return math.ZeroInt(), nil
	}
	r, ok := k.GetSettleRound(ctx)
	if !ok {
		return math.ZeroInt(), nil
	}
	return k.stepSettleRound(ctx, r, MaxSettleWorkPerBlock, mintable, capped, mint)
}

// stepSettleRound does up to budget units of the round's work: phase 1 walks
// whole delegators from the cursor, phase 2 credits pending entries. Each call
// makes progress (at least one delegator or entry). It funds the round when
// phase 1 ends and completes it when phase 2 has credited everything.
func (k Keeper) stepSettleRound(ctx sdk.Context, r types.SettleRound, budget int,
	mintable math.Int, capped bool, mint func(ctx sdk.Context, amount math.Int) error,
) (math.Int, error) {
	minted := math.ZeroInt()
	if r.Phase == types.SettlePhaseOwed {
		done, used := k.owedStep(ctx, &r, budget)
		budget -= used
		if !done {
			return minted, k.setSettleRound(ctx, r)
		}
		// Funding: surplus first, then mint, at most what the cap still allows.
		pool := k.GetPool(ctx)
		fromSurplus := k.Surplus(ctx, pool)
		if fromSurplus.GT(r.TotalOwed) {
			fromSurplus = r.TotalOwed
		}
		toMint := r.TotalOwed.Sub(fromSurplus)
		if capped && toMint.GT(mintable) {
			toMint = mintable
		}
		if toMint.IsNegative() {
			toMint = math.ZeroInt()
		}
		if toMint.IsPositive() {
			if err := mint(ctx, toMint); err != nil {
				return math.ZeroInt(), err
			}
		}
		minted = toMint
		r.Funded, r.ToMint = fromSurplus.Add(toMint), toMint
		r.Phase, r.Cursor = types.SettlePhaseCredit, nil
		pool.TotalMinted = pool.TotalMinted.Add(toMint)
		if err := k.setPool(ctx, pool); err != nil {
			return math.ZeroInt(), err
		}
		if budget < 1 {
			return minted, k.setSettleRound(ctx, r)
		}
	}
	done, err := k.creditStep(ctx, r, budget)
	if err != nil {
		return math.ZeroInt(), err
	}
	if !done {
		return minted, k.setSettleRound(ctx, r)
	}
	return minted, k.completeSettleRound(ctx, r)
}

// owedStep computes what the locks of whole delegators are owed, from the
// cursor, until budget locks have been read. It reports whether the walk
// reached the end of the delegator index, and the locks it read.
func (k Keeper) owedStep(ctx sdk.Context, r *types.SettleRound, budget int) (bool, int) {
	store := ctx.KVStore(k.storeKey)
	start := r.Cursor
	if start == nil || !bytes.HasPrefix(start, types.DelegatorIndexPrefix) {
		start = types.DelegatorIndexPrefix
	}
	it := store.Iterator(start, storetypes.PrefixEndBytes(types.DelegatorIndexPrefix))
	// One delegator at a time: its index entries are contiguous.
	type delegator struct {
		prefix []byte
		ids    []uint64
	}
	var dels []delegator
	used := 0
	var next []byte
	for ; it.Valid(); it.Next() {
		key := it.Key()
		n := len(types.DelegatorIndexPrefix)
		if len(key) < n+1 || len(key) < n+1+int(key[n])+8 {
			continue
		}
		prefix := key[:n+1+int(key[n])]
		if len(dels) == 0 || !bytes.Equal(dels[len(dels)-1].prefix, prefix) {
			if used >= budget {
				next = append([]byte{}, prefix...)
				break
			}
			dels = append(dels, delegator{prefix: append([]byte{}, prefix...)})
		}
		d := &dels[len(dels)-1]
		d.ids = append(d.ids, types.ParseU64(key[len(prefix):]))
		used++
	}
	it.Close()

	params := k.GetParams(ctx)
	s := &settleState{k: k, ctx: ctx, params: params,
		validators: map[string]*stakingtypes.Validator{}, lightNode: map[string]bool{}}
	parts := map[string]math.LegacyDec{}
	for _, v := range r.Validators {
		parts[v.Validator] = v.Rate
	}
	for _, d := range dels {
		locks := make([]types.Lock, 0, len(d.ids))
		for _, id := range d.ids {
			if l, ok := k.GetLock(ctx, id); ok {
				locks = append(locks, l)
			}
		}
		owed := make([]math.Int, len(locks))
		if r.Enabled {
			for _, it := range k.lockItems(ctx, s, params, locks, r.Base, parts, r.From, r.Now, r.Period) {
				owed[it.lockIdx] = it.owed
			}
		}
		for i, l := range locks {
			o := owed[i]
			if o.IsNil() {
				o = math.ZeroInt()
			}
			// A lock is visited in phase 2 when it is owed something, or when
			// it ended by the round's end (the round finalises it, as a
			// single-block settlement finalises every released lock).
			if o.IsPositive() || l.Released || l.EndTime <= r.Now {
				k.setPending(ctx, types.SettlePendingLockKey(l.ID), o)
				r.TotalOwed = r.TotalOwed.Add(o)
			}
		}
	}
	r.Cursor = next
	return next == nil, used
}

// creditStep credits up to budget pending entries, pro rata to what the round
// funded, and finalises the released locks the round ended. An entry whose
// lock is gone (unlocked early during the round) credits nothing: its share
// stays in the module account as surplus, as a forfeit does. It reports
// whether no entry is left.
func (k Keeper) creditStep(ctx sdk.Context, r types.SettleRound, budget int) (bool, error) {
	store := ctx.KVStore(k.storeKey)
	it := storetypes.KVStorePrefixIterator(store, types.SettlePendingPrefix)
	type entry struct {
		key  []byte
		owed math.Int
	}
	var entries []entry
	more := false
	for ; it.Valid(); it.Next() {
		if len(entries) >= budget {
			more = true
			break
		}
		owed, ok := math.NewIntFromString(string(it.Value()))
		if !ok {
			owed = math.ZeroInt()
		}
		entries = append(entries, entry{key: append([]byte{}, it.Key()...), owed: owed})
	}
	it.Close()

	pool := k.GetPool(ctx)
	n := len(types.SettlePendingPrefix)
	for _, e := range entries {
		store.Delete(e.key)
		c := types.ProRata(e.owed, r.Funded, r.TotalOwed)
		switch e.key[n] {
		case 'l':
			l, ok := k.GetLock(ctx, types.ParseU64(e.key[n+1:]))
			if !ok {
				continue
			}
			if c.IsPositive() {
				l.Accrued = l.Accrued.Add(c)
				pool.Outstanding = pool.Outstanding.Add(c)
			}
			if l.Released && l.EndTime <= r.Now {
				k.finalize(ctx, l)
			} else if c.IsPositive() {
				if err := k.setLock(ctx, l); err != nil {
					return false, err
				}
			}
		case 'o':
			if !c.IsPositive() || len(e.key) < n+2 {
				continue
			}
			op := sdk.AccAddress(e.key[n+2:])
			k.addClaimable(ctx, op, c)
			pool.Outstanding = pool.Outstanding.Add(c)
		}
	}
	if err := k.setPool(ctx, pool); err != nil {
		return false, err
	}
	return !more, nil
}

// completeSettleRound records the settled period on the pool, as a
// single-block settlement does, and removes the round.
func (k Keeper) completeSettleRound(ctx sdk.Context, r types.SettleRound) error {
	pool := k.GetPool(ctx)
	pool.LastOwed, pool.LastFunded, pool.LastMinted = r.TotalOwed, r.Funded, r.ToMint
	pool.LastBaseAPYBps = r.Base
	pool.LastSettleTime, pool.LastSettleHeight = r.Now, ctx.BlockHeight()
	if err := k.setPool(ctx, pool); err != nil {
		return err
	}
	ctx.KVStore(k.storeKey).Delete(types.SettleRoundKey)
	ctx.EventManager().EmitEvent(sdk.NewEvent(types.EventTypeBonusSettled,
		sdk.NewAttribute(types.AttributeKeyOwed, r.TotalOwed.String()),
		sdk.NewAttribute(types.AttributeKeyFunded, r.Funded.String()),
		sdk.NewAttribute(types.AttributeKeyMinted, r.ToMint.String()),
		sdk.NewAttribute(types.AttributeKeyBaseAPYBps, r.Base.String()),
		sdk.NewAttribute(types.AttributeKeyPeriodSeconds, strconv.FormatInt(r.Period, 10)),
		sdk.NewAttribute("start_height", strconv.FormatInt(r.StartHeight, 10)),
	))
	return nil
}

// settlePendingEntries lists the pending entries of the running round, for
// export.
func (k Keeper) settlePendingEntries(ctx sdk.Context) []types.SettlePending {
	it := storetypes.KVStorePrefixIterator(ctx.KVStore(k.storeKey), types.SettlePendingPrefix)
	defer it.Close()
	n := len(types.SettlePendingPrefix)
	var out []types.SettlePending
	for ; it.Valid(); it.Next() {
		key := it.Key()
		owed, ok := math.NewIntFromString(string(it.Value()))
		if !ok || len(key) < n+2 {
			continue
		}
		switch key[n] {
		case 'l':
			out = append(out, types.SettlePending{LockID: types.ParseU64(key[n+1:]), Owed: owed})
		case 'o':
			out = append(out, types.SettlePending{Operator: sdk.AccAddress(key[n+2:]).String(), Owed: owed})
		}
	}
	return out
}
