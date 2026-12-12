package keeper

import (
	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/stakingtier/types"
)

// ClaimBonus pays holder everything credited to them: their claimable balance
// (validator self-bond bonus, expired locks) and the accrued bonus of every
// lock they hold. Claiming works with the module disabled by governance: what
// was credited is owed.
func (k Keeper) ClaimBonus(ctx sdk.Context, holder string) (math.Int, error) {
	if !featureOn(ctx) {
		return math.ZeroInt(), types.ErrFeatureNotActive
	}
	addr, err := sdk.AccAddressFromBech32(holder)
	if err != nil {
		return math.ZeroInt(), err
	}
	total := k.GetClaimable(ctx, addr)
	locks := k.LocksOf(ctx, addr)
	for _, l := range locks {
		total = total.Add(l.Accrued)
	}
	if !total.IsPositive() {
		return math.ZeroInt(), types.ErrNothingToClaim
	}
	for _, l := range locks {
		if !l.Accrued.IsPositive() {
			continue
		}
		l.Accrued = math.ZeroInt()
		if err := k.setLock(ctx, l); err != nil {
			return math.ZeroInt(), err
		}
	}
	k.setClaimable(ctx, addr, math.ZeroInt())

	coins := sdk.NewCoins(sdk.NewCoin(k.bondDenom(ctx), total))
	if err := k.bank.SendCoinsFromModuleToAccount(ctx, types.ModuleName, addr, coins); err != nil {
		return math.ZeroInt(), err
	}
	pool := k.GetPool(ctx)
	pool.Outstanding = pool.Outstanding.Sub(total)
	pool.TotalPaid = pool.TotalPaid.Add(total)
	if err := k.setPool(ctx, pool); err != nil {
		return math.ZeroInt(), err
	}
	ctx.EventManager().EmitEvent(sdk.NewEvent(types.EventTypeBonusClaimed,
		sdk.NewAttribute(types.AttributeKeyDelegator, holder),
		sdk.NewAttribute(types.AttributeKeyAmount, total.String()),
	))
	return total, nil
}
