package keeper

import (
	"fmt"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
)

// CreatePool implements the AMM keeper's pool-creation logic. The first
// deposit defines the pool's price; subsequent liquidity must enter at the
// same ratio. LP tokens are minted to the creator equal to sqrt(dx*dy).
func (k Keeper) CreatePool(ctx sdk.Context, msg ammtypes.MsgCreatePool) (ammtypes.Pool, math.Int, error) {
	params := k.GetParams(ctx)
	if !params.Enabled {
		return ammtypes.Pool{}, math.ZeroInt(), ammtypes.ErrPoolPaused
	}
	if msg.PoolType == ammtypes.PoolTypeStableSwap {
		if msg.AmplificationCoefficient < 1 || msg.AmplificationCoefficient > 5000 {
			return ammtypes.Pool{}, math.ZeroInt(), ammtypes.ErrInvalidParams
		}
	}

	creator, err := sdk.AccAddressFromBech32(msg.Creator)
	if err != nil {
		return ammtypes.Pool{}, math.ZeroInt(), err
	}

	// Sort denoms so TokenA < TokenB.
	dA, dB := msg.InitialDepositA, msg.InitialDepositB
	if dA.Denom > dB.Denom {
		dA, dB = dB, dA
	}
	if dA.Denom == dB.Denom {
		return ammtypes.Pool{}, math.ZeroInt(), ammtypes.ErrSameDenom
	}

	// From amm-stable-pool-equal-decimals a stable_swap pool needs two denoms
	// of equal decimals when both are known.
	if msg.PoolType == ammtypes.PoolTypeStableSwap {
		if err := k.requireStableDecimalsMatch(ctx, dA.Denom, dB.Denom); err != nil {
			return ammtypes.Pool{}, math.ZeroInt(), err
		}
	}

	// From amm-respects-send-enabled both deposit denoms and the fee denom
	// must be transferable.
	if err := k.requireSendEnabled(ctx, dA.Denom, dB.Denom, sdk.DefaultBondDenom); err != nil {
		return ammtypes.Pool{}, math.ZeroInt(), err
	}

	// Reject if a pool for this pair already exists.
	if _, exists := k.GetPoolByDenoms(ctx, dA.Denom, dB.Denom); exists {
		return ammtypes.Pool{}, math.ZeroInt(), ammtypes.ErrPoolAlreadyExists
	}

	// MinLiquidity check (against the smaller side).
	smaller := dA.Amount
	if dB.Amount.LT(smaller) {
		smaller = dB.Amount
	}
	if smaller.LT(params.MinLiquidity) {
		return ammtypes.Pool{}, math.ZeroInt(), ammtypes.ErrBelowMinLiquidity
	}

	// MaxPoolsPerCreator (0 means unlimited).
	if params.MaxPoolsPerCreator > 0 {
		count := k.countPoolsForCreator(ctx, creator)
		if count >= int(params.MaxPoolsPerCreator) {
			return ammtypes.Pool{}, math.ZeroInt(), ammtypes.ErrPoolLimitReached
		}
	}

	// Move funds: creator → AMM module account.
	if err := k.bank.SendCoinsFromAccountToModule(ctx, creator, ammtypes.ModuleName, sdk.NewCoins(dA, dB)); err != nil {
		return ammtypes.Pool{}, math.ZeroInt(), err
	}

	// Pool creation fee, burned. From the v3.2.2 plan height the burn goes
	// through x/burn so it is recorded under BurnSourceAMM (burnPoolCreationFee).
	if params.PoolCreationFee.IsPositive() {
		feeCoin := sdk.NewCoin(sdk.DefaultBondDenom, params.PoolCreationFee)
		// Pull from creator separately; if the creator has insufficient bond
		// denom, fail without leaving funds in the module.
		if err := k.bank.SendCoinsFromAccountToModule(ctx, creator, ammtypes.ModuleName, sdk.NewCoins(feeCoin)); err != nil {
			// Roll back the deposit before returning.
			_ = k.bank.SendCoinsFromModuleToAccount(ctx, ammtypes.ModuleName, creator, sdk.NewCoins(dA, dB))
			return ammtypes.Pool{}, math.ZeroInt(), err
		}
		if err := k.burnPoolCreationFee(ctx, feeCoin); err != nil {
			return ammtypes.Pool{}, math.ZeroInt(), err
		}
	}

	id := k.nextPoolID(ctx)
	lpMinted, dxUsed, dyUsed, err := computeAddLiquidity(ammtypes.Pool{LPSupply: math.ZeroInt()}, dA.Amount, dB.Amount)
	if err != nil {
		return ammtypes.Pool{}, math.ZeroInt(), err
	}
	pool := ammtypes.Pool{
		ID:               id,
		Type:             msg.PoolType,
		Creator:          creator.String(),
		TokenA:           dA.Denom,
		TokenB:           dB.Denom,
		ReserveA:         dxUsed,
		ReserveB:         dyUsed,
		LPSupply:         lpMinted,
		LPDenom:          ammtypes.LPDenomFor(id),
		CreatedAt:        ctx.BlockHeight(),
		Status:           ammtypes.PoolStatusActive,
		WeightedAvgPrice: math.LegacyZeroDec(),
	}
	if msg.PoolType == ammtypes.PoolTypeStableSwap {
		pool.AmplificationCoefficient = msg.AmplificationCoefficient
	}
	if err := k.writePool(ctx, pool); err != nil {
		return ammtypes.Pool{}, math.ZeroInt(), err
	}
	k.setNextPoolID(ctx, id+1)
	if err := k.addLPBalance(ctx, id, creator, lpMinted); err != nil {
		return ammtypes.Pool{}, math.ZeroInt(), err
	}

	ctx.EventManager().EmitEvent(sdk.NewEvent(
		ammtypes.EventTypePoolCreated,
		sdk.NewAttribute(ammtypes.AttrKeyPoolID, fmt.Sprintf("%d", id)),
		sdk.NewAttribute(ammtypes.AttrKeyPoolType, string(pool.Type)),
		sdk.NewAttribute(ammtypes.AttrKeySender, msg.Creator),
		sdk.NewAttribute(ammtypes.AttrKeyTokenA, dA.String()),
		sdk.NewAttribute(ammtypes.AttrKeyTokenB, dB.String()),
		sdk.NewAttribute(ammtypes.AttrKeyLPMinted, lpMinted.String()),
		sdk.NewAttribute(ammtypes.AttrKeyLPDenom, pool.LPDenom),
	))
	return pool, lpMinted, nil
}

// AddLiquidity adds proportional liquidity to an existing pool.
func (k Keeper) AddLiquidity(ctx sdk.Context, msg ammtypes.MsgAddLiquidity) (math.Int, error) {
	if !k.GetParams(ctx).Enabled {
		return math.ZeroInt(), ammtypes.ErrPoolPaused
	}
	pool, ok := k.GetPool(ctx, msg.PoolID)
	if !ok {
		return math.ZeroInt(), ammtypes.ErrPoolNotFound
	}
	if pool.Status != ammtypes.PoolStatusActive {
		return math.ZeroInt(), ammtypes.ErrPoolPaused
	}

	sender, err := sdk.AccAddressFromBech32(msg.Sender)
	if err != nil {
		return math.ZeroInt(), err
	}
	if err := k.requireSendEnabled(ctx, pool.TokenA, pool.TokenB); err != nil {
		return math.ZeroInt(), err
	}

	// Coerce to TokenA/TokenB ordering.
	dx, dy := msg.AmountA, msg.AmountB
	if dx.Denom != pool.TokenA || dy.Denom != pool.TokenB {
		if dx.Denom == pool.TokenB && dy.Denom == pool.TokenA {
			dx, dy = dy, dx
		} else {
			return math.ZeroInt(), ammtypes.ErrInvalidDenoms
		}
	}

	lpMinted, dxUsed, dyUsed, err := computeAddLiquidity(pool, dx.Amount, dy.Amount)
	if err != nil {
		return math.ZeroInt(), err
	}
	if lpMinted.LT(msg.MinLPOut) {
		return math.ZeroInt(), ammtypes.ErrSlippageExceeded
	}

	deposit := sdk.NewCoins(sdk.NewCoin(pool.TokenA, dxUsed), sdk.NewCoin(pool.TokenB, dyUsed))
	if err := k.bank.SendCoinsFromAccountToModule(ctx, sender, ammtypes.ModuleName, deposit); err != nil {
		return math.ZeroInt(), err
	}

	pool.ReserveA = pool.ReserveA.Add(dxUsed)
	pool.ReserveB = pool.ReserveB.Add(dyUsed)
	pool.LPSupply = pool.LPSupply.Add(lpMinted)
	if err := k.writePool(ctx, pool); err != nil {
		return math.ZeroInt(), err
	}
	if err := k.addLPBalance(ctx, pool.ID, sender, lpMinted); err != nil {
		return math.ZeroInt(), err
	}

	ctx.EventManager().EmitEvent(sdk.NewEvent(
		ammtypes.EventTypeLiquidityAdded,
		sdk.NewAttribute(ammtypes.AttrKeyPoolID, fmt.Sprintf("%d", pool.ID)),
		sdk.NewAttribute(ammtypes.AttrKeySender, msg.Sender),
		sdk.NewAttribute(ammtypes.AttrKeyTokensIn, deposit.String()),
		sdk.NewAttribute(ammtypes.AttrKeyLPMinted, lpMinted.String()),
		sdk.NewAttribute(ammtypes.AttrKeyReserveA, pool.ReserveA.String()),
		sdk.NewAttribute(ammtypes.AttrKeyReserveB, pool.ReserveB.String()),
	))
	return lpMinted, nil
}

// RemoveLiquidity burns LP tokens and returns proportional reserves.
func (k Keeper) RemoveLiquidity(ctx sdk.Context, msg ammtypes.MsgRemoveLiquidity) (sdk.Coin, sdk.Coin, error) {
	if !k.GetParams(ctx).Enabled {
		return sdk.Coin{}, sdk.Coin{}, ammtypes.ErrPoolPaused
	}
	pool, ok := k.GetPool(ctx, msg.PoolID)
	if !ok {
		return sdk.Coin{}, sdk.Coin{}, ammtypes.ErrPoolNotFound
	}
	if pool.Status != ammtypes.PoolStatusActive {
		return sdk.Coin{}, sdk.Coin{}, ammtypes.ErrPoolPaused
	}
	sender, err := sdk.AccAddressFromBech32(msg.Sender)
	if err != nil {
		return sdk.Coin{}, sdk.Coin{}, err
	}
	if err := k.requireSendEnabled(ctx, pool.TokenA, pool.TokenB); err != nil {
		return sdk.Coin{}, sdk.Coin{}, err
	}
	if k.GetLPBalance(ctx, pool.ID, sender).LT(msg.LPAmount) {
		return sdk.Coin{}, sdk.Coin{}, ammtypes.ErrInsufficientLiquidity
	}
	retA, retB, err := computeRemoveLiquidity(pool, msg.LPAmount)
	if err != nil {
		return sdk.Coin{}, sdk.Coin{}, err
	}
	if retA.LT(msg.MinAmountA) || retB.LT(msg.MinAmountB) {
		return sdk.Coin{}, sdk.Coin{}, ammtypes.ErrSlippageExceeded
	}
	if err := k.subLPBalance(ctx, pool.ID, sender, msg.LPAmount); err != nil {
		return sdk.Coin{}, sdk.Coin{}, err
	}

	out := sdk.NewCoins(sdk.NewCoin(pool.TokenA, retA), sdk.NewCoin(pool.TokenB, retB))
	if err := k.bank.SendCoinsFromModuleToAccount(ctx, ammtypes.ModuleName, sender, out); err != nil {
		return sdk.Coin{}, sdk.Coin{}, err
	}

	pool.ReserveA = pool.ReserveA.Sub(retA)
	pool.ReserveB = pool.ReserveB.Sub(retB)
	pool.LPSupply = pool.LPSupply.Sub(msg.LPAmount)
	if err := k.writePool(ctx, pool); err != nil {
		return sdk.Coin{}, sdk.Coin{}, err
	}

	coinA := sdk.NewCoin(pool.TokenA, retA)
	coinB := sdk.NewCoin(pool.TokenB, retB)
	ctx.EventManager().EmitEvent(sdk.NewEvent(
		ammtypes.EventTypeLiquidityRemoved,
		sdk.NewAttribute(ammtypes.AttrKeyPoolID, fmt.Sprintf("%d", pool.ID)),
		sdk.NewAttribute(ammtypes.AttrKeySender, msg.Sender),
		sdk.NewAttribute(ammtypes.AttrKeyTokensOut, out.String()),
		sdk.NewAttribute(ammtypes.AttrKeyLPBurned, msg.LPAmount.String()),
		sdk.NewAttribute(ammtypes.AttrKeyReserveA, pool.ReserveA.String()),
		sdk.NewAttribute(ammtypes.AttrKeyReserveB, pool.ReserveB.String()),
	))
	return coinA, coinB, nil
}

// SwapExactIn enforces a fixed input and a minimum output. The input fee is
// taken inside the pricing function. From the v3.2.2 plan height the protocol
// share of that fee leaves the pool (see routeProtocolFee) and the rest stays
// with the liquidity providers; below it the whole fee stays in the pool.
func (k Keeper) SwapExactIn(ctx sdk.Context, msg ammtypes.MsgSwapExactIn) (math.Int, error) {
	if !k.GetParams(ctx).Enabled {
		return math.ZeroInt(), ammtypes.ErrPoolPaused
	}
	pool, ok := k.GetPool(ctx, msg.PoolID)
	if !ok {
		return math.ZeroInt(), ammtypes.ErrPoolNotFound
	}
	if pool.Status != ammtypes.PoolStatusActive {
		return math.ZeroInt(), ammtypes.ErrPoolPaused
	}
	sender, err := sdk.AccAddressFromBech32(msg.Sender)
	if err != nil {
		return math.ZeroInt(), err
	}
	if err := k.requireSendEnabled(ctx, pool.TokenA, pool.TokenB); err != nil {
		return math.ZeroInt(), err
	}
	if !swapIntegrityOn(ctx) {
		return k.swapExactInLegacy(ctx, msg, pool, sender)
	}
	return k.swapExactInV2(ctx, msg, pool, sender)
}

// SwapExactOut enforces a fixed output and a maximum input.
func (k Keeper) SwapExactOut(ctx sdk.Context, msg ammtypes.MsgSwapExactOut) (math.Int, error) {
	if !k.GetParams(ctx).Enabled {
		return math.ZeroInt(), ammtypes.ErrPoolPaused
	}
	pool, ok := k.GetPool(ctx, msg.PoolID)
	if !ok {
		return math.ZeroInt(), ammtypes.ErrPoolNotFound
	}
	if pool.Status != ammtypes.PoolStatusActive {
		return math.ZeroInt(), ammtypes.ErrPoolPaused
	}
	sender, err := sdk.AccAddressFromBech32(msg.Sender)
	if err != nil {
		return math.ZeroInt(), err
	}
	if err := k.requireSendEnabled(ctx, pool.TokenA, pool.TokenB); err != nil {
		return math.ZeroInt(), err
	}
	if !swapIntegrityOn(ctx) {
		return k.swapExactOutLegacy(ctx, msg, pool, sender)
	}
	return k.swapExactOutV2(ctx, msg, pool, sender)
}

// SwapFromEVM is the cross-VM entry point. The caller (x/crossvm precompile)
// has already authenticated the user; this method pulls funds from `from`
// and credits the output back to `from`. Pool routing must be supplied by
// the caller in the form of (denomIn, denomOut); the keeper picks the pool
// for that denom pair, or fails if none exists.
//
// NOT WIRED (audit 2026-10-25): no precompile, message or keeper calls this
// today; the module adapter only forwards it. It moves funds out of `from`
// with no signature check of its own, so whoever wires it must derive `from`
// from the EVM call frame (contract.Caller(), as the cross-VM bridge does in
// x/vm/precompiles/crossvm_bridge.go), never from calldata or any other
// caller-supplied field. Taking it from calldata would let any contract swap
// any account's balance.
func (k Keeper) SwapFromEVM(ctx sdk.Context, from sdk.AccAddress, denomIn string, amountIn math.Int, denomOut string, minOut math.Int) (math.Int, error) {
	pool, ok := k.GetPoolByDenoms(ctx, denomIn, denomOut)
	if !ok {
		return math.ZeroInt(), ammtypes.ErrPoolNotFound
	}
	return k.SwapExactIn(ctx, ammtypes.MsgSwapExactIn{
		Sender:   from.String(),
		PoolID:   pool.ID,
		TokenIn:  sdk.NewCoin(denomIn, amountIn),
		DenomOut: denomOut,
		MinOut:   minOut,
	})
}

// countPoolsForCreator returns how many pools the given creator has created.
func (k Keeper) countPoolsForCreator(ctx sdk.Context, creator sdk.AccAddress) int {
	prefix := poolsByCreatorPrefix(creator)
	iter := k.store(ctx).Iterator(prefix, append(append([]byte{}, prefix...), 0xFF))
	defer iter.Close()
	count := 0
	for ; iter.Valid(); iter.Next() {
		count++
	}
	return count
}
