package keeper

import (
	"fmt"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
)

// The swap handlers as they ran up to the v3.2.2 plan height. They are kept
// byte-for-byte (same checks, same store reads, same events, same gas) so a
// node replaying history computes what the validators computed; below the
// amm-swap-integrity switch the handlers in msg_handlers.go hand over to these
// after their common prefix (params enabled, pool lookup, pool status, sender).
//
// Known defects, fixed only in swap_v2.go: neither handler binds the counter
// denomination to the pool (SwapExactIn pays msg.DenomOut, SwapExactOut pulls
// msg.DenomIn), SwapExactOut prices StableSwap pools with the constant-product
// inverse, the protocol fee is never taken and max_swap_impact_bps is not
// enforced.

// swapExactInLegacy is SwapExactIn below the v3.2.2 plan height.
func (k Keeper) swapExactInLegacy(ctx sdk.Context, msg ammtypes.MsgSwapExactIn, pool ammtypes.Pool, sender sdk.AccAddress) (math.Int, error) {
	params := k.GetParams(ctx)
	var out math.Int
	var err error
	switch pool.Type {
	case ammtypes.PoolTypeConstantProduct:
		out, _, err = computeCPSwapOut(pool, msg.TokenIn.Denom, msg.TokenIn.Amount, params.SwapFeeBps)
	case ammtypes.PoolTypeStableSwap:
		out, _, err = computeStableSwapOut(pool, msg.TokenIn.Denom, msg.TokenIn.Amount, params.SwapFeeBps)
	default:
		return math.ZeroInt(), ammtypes.ErrInvalidPoolType
	}
	if err != nil {
		return math.ZeroInt(), err
	}
	if out.LT(msg.MinOut) {
		return math.ZeroInt(), ammtypes.ErrSlippageExceeded
	}
	// Slippage cap (impact relative to mid-price).
	if params.MaxSwapImpactBps > 0 && pool.WeightedAvgPrice.IsPositive() {
		// Cap is enforced loosely: we already abort on MinOut, which is
		// tighter when the user supplies it. The MaxSwapImpactBps protects
		// users who supply MinOut=0; reject swaps where amount-out is more
		// than (1 - cap) below the pre-swap mid-price expectation.
		_ = params.MaxSwapImpactBps // defer formal calc to a follow-up commit
	}

	// Pull input from sender.
	if err := k.bank.SendCoinsFromAccountToModule(ctx, sender, ammtypes.ModuleName, sdk.NewCoins(msg.TokenIn)); err != nil {
		return math.ZeroInt(), err
	}
	// Push output to sender.
	outCoin := sdk.NewCoin(msg.DenomOut, out)
	if err := k.bank.SendCoinsFromModuleToAccount(ctx, ammtypes.ModuleName, sender, sdk.NewCoins(outCoin)); err != nil {
		return math.ZeroInt(), err
	}

	// Update reserves: input increased, output decreased.
	if msg.TokenIn.Denom == pool.TokenA {
		pool.ReserveA = pool.ReserveA.Add(msg.TokenIn.Amount)
		pool.ReserveB = pool.ReserveB.Sub(out)
	} else {
		pool.ReserveB = pool.ReserveB.Add(msg.TokenIn.Amount)
		pool.ReserveA = pool.ReserveA.Sub(out)
	}
	if err := k.writePool(ctx, pool); err != nil {
		return math.ZeroInt(), err
	}

	ctx.EventManager().EmitEvent(sdk.NewEvent(
		ammtypes.EventTypeSwap,
		sdk.NewAttribute(ammtypes.AttrKeyPoolID, fmt.Sprintf("%d", pool.ID)),
		sdk.NewAttribute(ammtypes.AttrKeySender, msg.Sender),
		sdk.NewAttribute(ammtypes.AttrKeyDenomIn, msg.TokenIn.Denom),
		sdk.NewAttribute(ammtypes.AttrKeyDenomOut, msg.DenomOut),
		sdk.NewAttribute(ammtypes.AttrKeyAmountIn, msg.TokenIn.Amount.String()),
		sdk.NewAttribute(ammtypes.AttrKeyAmountOut, out.String()),
		sdk.NewAttribute(ammtypes.AttrKeyFeeBps, fmt.Sprintf("%d", params.SwapFeeBps)),
	))
	return out, nil
}

// swapExactOutLegacy is SwapExactOut below the v3.2.2 plan height.
func (k Keeper) swapExactOutLegacy(ctx sdk.Context, msg ammtypes.MsgSwapExactOut, pool ammtypes.Pool, sender sdk.AccAddress) (math.Int, error) {
	params := k.GetParams(ctx)
	in, _, err := computeCPSwapIn(pool, msg.TokenOut.Denom, msg.TokenOut.Amount, params.SwapFeeBps)
	if err != nil {
		return math.ZeroInt(), err
	}
	if in.GT(msg.MaxIn) {
		return math.ZeroInt(), ammtypes.ErrSlippageExceeded
	}

	inCoin := sdk.NewCoin(msg.DenomIn, in)
	if err := k.bank.SendCoinsFromAccountToModule(ctx, sender, ammtypes.ModuleName, sdk.NewCoins(inCoin)); err != nil {
		return math.ZeroInt(), err
	}
	if err := k.bank.SendCoinsFromModuleToAccount(ctx, ammtypes.ModuleName, sender, sdk.NewCoins(msg.TokenOut)); err != nil {
		return math.ZeroInt(), err
	}

	if msg.DenomIn == pool.TokenA {
		pool.ReserveA = pool.ReserveA.Add(in)
		pool.ReserveB = pool.ReserveB.Sub(msg.TokenOut.Amount)
	} else {
		pool.ReserveB = pool.ReserveB.Add(in)
		pool.ReserveA = pool.ReserveA.Sub(msg.TokenOut.Amount)
	}
	if err := k.writePool(ctx, pool); err != nil {
		return math.ZeroInt(), err
	}

	ctx.EventManager().EmitEvent(sdk.NewEvent(
		ammtypes.EventTypeSwap,
		sdk.NewAttribute(ammtypes.AttrKeyPoolID, fmt.Sprintf("%d", pool.ID)),
		sdk.NewAttribute(ammtypes.AttrKeySender, msg.Sender),
		sdk.NewAttribute(ammtypes.AttrKeyDenomIn, msg.DenomIn),
		sdk.NewAttribute(ammtypes.AttrKeyDenomOut, msg.TokenOut.Denom),
		sdk.NewAttribute(ammtypes.AttrKeyAmountIn, in.String()),
		sdk.NewAttribute(ammtypes.AttrKeyAmountOut, msg.TokenOut.Amount.String()),
		sdk.NewAttribute(ammtypes.AttrKeyFeeBps, fmt.Sprintf("%d", params.SwapFeeBps)),
	))
	return in, nil
}
