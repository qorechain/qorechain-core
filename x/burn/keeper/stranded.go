package keeper

import (
	"encoding/json"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/burn/types"
)

// GetStrandedRewards reads the record. A missing record reads back
// uninitialized, which is the signal that the snapshot has not been taken.
func (k Keeper) GetStrandedRewards(ctx sdk.Context) types.StrandedRewards {
	bz := ctx.KVStore(k.storeKey).Get(types.StrandedRewardsKey)
	if bz == nil {
		return types.StrandedRewards{}.Normalized()
	}
	var rec types.StrandedRewards
	if err := json.Unmarshal(bz, &rec); err != nil {
		k.logger.Error("failed to unmarshal stranded rewards record", "error", err)
		return types.StrandedRewards{}.Normalized()
	}
	return rec.Normalized()
}

// SetStrandedRewards writes the record.
func (k Keeper) SetStrandedRewards(ctx sdk.Context, rec types.StrandedRewards) error {
	rec = rec.Normalized()
	if err := rec.Validate(); err != nil {
		return err
	}
	bz, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	ctx.KVStore(k.storeKey).Set(types.StrandedRewardsKey, bz)
	return nil
}

// EnsureStrandedSnapshot records, once, how much of the distribution module's
// balance backs no claim: the balance minus the rewards the module actually
// owes (outstanding rewards, the community pool it still holds, and the
// commission validators have not withdrawn). Everything above that total was
// put there by a plain module-to-module transfer and can never be withdrawn by
// anyone, which is what makes it releasable by vote.
//
// Called by the release upgrade handler, at one height on every node.
// Idempotent: an established record is returned untouched.
func (k Keeper) EnsureStrandedSnapshot(ctx sdk.Context) types.StrandedRewards {
	rec := k.GetStrandedRewards(ctx)
	if rec.Initialized {
		return rec
	}
	balance := k.bankKeeper.GetBalance(ctx, k.distributionModuleAddress(), types.BondDenom).Amount
	owed := k.distrKeeper.TotalOwed(ctx)
	stranded := balance.Sub(owed)
	if stranded.IsNegative() {
		// The ledger says the module owes more than it holds. That is not a
		// condition this release should paper over by releasing something, so
		// the snapshot records nothing.
		stranded = math.ZeroInt()
	}
	rec = types.StrandedRewards{
		Reserved:       stranded,
		Released:       math.ZeroInt(),
		Initialized:    true,
		SnapshotHeight: ctx.BlockHeight(),
	}
	if err := k.SetStrandedRewards(ctx, rec); err != nil {
		panic(err)
	}
	k.logger.Info("stranded staker share recorded at upgrade",
		"height", ctx.BlockHeight(),
		"distribution_balance", balance.String(),
		"owed_to_stakers", owed.String(),
		"stranded", stranded.String(),
	)
	return rec
}

// CorrectStrandedReserve is the one-time v3.2.3 correction of the snapshot
// EnsureStrandedSnapshot took at the v3.2.0 height. That
// snapshot subtracted the unwithdrawn validator commission twice, because the
// SDK already counts it inside the outstanding rewards, so on mainnet about
// 3.81M QOR that backs no claim was left out of the releasable reserve.
//
// It recomputes what is stranded today as the distribution module's balance
// minus ClaimsOwed (outstanding rewards plus the community pool). Coins
// already released have left that balance, so the result is the amount still
// releasable and is compared with Reserved directly. The reserve is only ever
// raised: if the recomputed value is not larger, the record is left as it is.
// A record that was never initialized is left alone too; establishing it is
// the release handler's job, not this correction's.
//
// Called by the v3.2.3 upgrade handler, at one height on every node. It
// returns the record before and after, and whether it changed.
func (k Keeper) CorrectStrandedReserve(ctx sdk.Context) (before, after types.StrandedRewards, changed bool, err error) {
	before = k.GetStrandedRewards(ctx)
	after = before
	if !before.Initialized {
		k.logger.Info("stranded reserve correction skipped: no snapshot recorded",
			"height", ctx.BlockHeight())
		return before, after, false, nil
	}
	balance := k.bankKeeper.GetBalance(ctx, k.distributionModuleAddress(), types.BondDenom).Amount
	owed := k.distrKeeper.ClaimsOwed(ctx)
	stranded := balance.Sub(owed)
	if stranded.GT(before.Reserved) {
		after.Reserved = stranded
		if err := k.SetStrandedRewards(ctx, after); err != nil {
			return before, before, false, err
		}
		changed = true
	}
	k.logger.Info("stranded reserve corrected at upgrade",
		"height", ctx.BlockHeight(),
		"distribution_balance", balance.String(),
		"claims_owed", owed.String(),
		"old_reserved", before.Reserved.String(),
		"new_reserved", after.Reserved.String(),
		"released", after.Released.String(),
		"changed", changed,
	)
	return before, after, changed, nil
}

// ReleaseLiveSurplusBoundEnabled answers, per block and from chain state,
// whether a release is also bounded by the distribution module's live surplus
// (feature burn-release-live-surplus-bound, v3.2.9). The application wires it.
// Nil means ON: the switch stops a release from taking coins that back reward
// claims, so a harness that forgets the wiring gets the bound, never the
// over-release.
var ReleaseLiveSurplusBoundEnabled func(ctx sdk.Context) bool

func releaseLiveSurplusBoundOn(ctx sdk.Context) bool {
	return ReleaseLiveSurplusBoundEnabled == nil || ReleaseLiveSurplusBoundEnabled(ctx)
}

// ReleaseStranded moves part of the recorded amount out of the distribution
// module account. Governance-gated at the message layer: nobody earned these
// coins, so where they go is a decision rather than a race.
func (k Keeper) ReleaseStranded(ctx sdk.Context, amount math.Int, destination string) error {
	if amount.IsNil() || !amount.IsPositive() {
		return types.ErrInvalidAmount.Wrap("release amount must be positive")
	}
	rec := k.GetStrandedRewards(ctx)
	if !rec.Initialized {
		return types.ErrInvalidAmount.Wrap(
			"the stranded share has not been recorded yet; it is established by the release upgrade handler")
	}
	if amount.GT(rec.Reserved) {
		return types.ErrInvalidAmount.Wrapf(
			"cannot release %s uqor, the recorded stranded share is %s uqor", amount, rec.Reserved)
	}
	addr, err := sdk.AccAddressFromBech32(destination)
	if err != nil {
		return types.ErrInvalidAmount.Wrapf("invalid destination: %v", err)
	}
	// From burn-release-live-surplus-bound the release must
	// also fit in what the distribution module holds beyond what it owes now,
	// so a reserve that exceeds the live surplus can never pay out coins that
	// back delegators' rewards. Below the switch nothing more is read.
	if releaseLiveSurplusBoundOn(ctx) {
		balance := k.bankKeeper.GetBalance(ctx, k.distributionModuleAddress(), types.BondDenom).Amount
		surplus := balance.Sub(k.distrKeeper.ClaimsOwed(ctx))
		if amount.GT(surplus) {
			if surplus.IsNegative() {
				surplus = math.ZeroInt()
			}
			return types.ErrInvalidAmount.Wrapf(
				"cannot release %s uqor, the distribution module holds %s uqor beyond what it owes", amount, surplus)
		}
	}
	coins := sdk.NewCoins(sdk.NewCoin(types.BondDenom, amount))
	if err := k.bankKeeper.SendCoinsFromModuleToAccount(ctx, distributionModuleName, addr, coins); err != nil {
		return err
	}
	rec.Reserved = rec.Reserved.Sub(amount)
	rec.Released = rec.Released.Add(amount)
	if err := k.SetStrandedRewards(ctx, rec); err != nil {
		return err
	}
	ctx.EventManager().EmitEvent(sdk.NewEvent(
		"burn_stranded_released",
		sdk.NewAttribute("amount", coins.String()),
		sdk.NewAttribute("destination", destination),
		sdk.NewAttribute("remaining", rec.Reserved.String()),
	))
	k.logger.Info("stranded staker share released",
		"amount", coins.String(), "destination", destination, "remaining", rec.Reserved.String())
	return nil
}
