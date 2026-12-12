package keeper

import (
	"encoding/json"
	"fmt"
	"math/big"

	"cosmossdk.io/errors"
	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
)

// The swap handlers from the v3.2.2 plan height (amm-swap-integrity), with the
// protocol fee (amm-protocol-fee) and the impact cap (amm-swap-impact-cap)
// layered on them. They run after the common prefix in msg_handlers.go.

// swapExactInV2 is SwapExactIn from the v3.2.2 plan height.
func (k Keeper) swapExactInV2(ctx sdk.Context, msg ammtypes.MsgSwapExactIn, pool ammtypes.Pool, sender sdk.AccAddress) (math.Int, error) {
	inIsA, err := pairSides(pool, msg.TokenIn.Denom, msg.DenomOut)
	if err != nil {
		return math.ZeroInt(), err
	}
	params := k.GetParams(ctx)
	q, err := quoteExactInV2(pool, inIsA, msg.TokenIn.Amount, params.SwapFeeBps)
	k.chargeSolveGas(ctx, q.solves)
	if err != nil {
		return math.ZeroInt(), err
	}
	out := q.amountOutInt()
	minOut := msg.MinOut
	if minOut.IsNil() {
		minOut = math.ZeroInt()
	}
	if out.LT(minOut) {
		return math.ZeroInt(), ammtypes.ErrSlippageExceeded
	}
	if err := k.enforceImpactCap(ctx, pool, inIsA, q, params, minOut.IsZero(), false); err != nil {
		return math.ZeroInt(), err
	}
	if err := k.settleSwap(ctx, pool, inIsA, sender, q, params); err != nil {
		return math.ZeroInt(), err
	}
	return out, nil
}

// swapExactOutV2 is SwapExactOut from the v3.2.2 plan height.
func (k Keeper) swapExactOutV2(ctx sdk.Context, msg ammtypes.MsgSwapExactOut, pool ammtypes.Pool, sender sdk.AccAddress) (math.Int, error) {
	inIsA, err := pairSides(pool, msg.DenomIn, msg.TokenOut.Denom)
	if err != nil {
		return math.ZeroInt(), err
	}
	params := k.GetParams(ctx)
	q, err := quoteExactOutV2(pool, inIsA, msg.TokenOut.Amount, params.SwapFeeBps)
	k.chargeSolveGas(ctx, q.solves)
	if err != nil {
		return math.ZeroInt(), err
	}
	in := q.amountInInt()
	if msg.MaxIn.IsNil() || in.GT(msg.MaxIn) {
		return math.ZeroInt(), ammtypes.ErrSlippageExceeded
	}
	// A MaxIn at or above the whole input-side reserve bounds nothing.
	unbounded := msg.MaxIn.BigInt().Cmp(q.x) >= 0
	if err := k.enforceImpactCap(ctx, pool, inIsA, q, params, unbounded, true); err != nil {
		return math.ZeroInt(), err
	}
	if err := k.settleSwap(ctx, pool, inIsA, sender, q, params); err != nil {
		return math.ZeroInt(), err
	}
	return in, nil
}

// settleSwap moves the coins of a priced swap and books it on the pool: the
// input (in the pool's input denomination) comes in, the output (in the pool's
// other denomination) goes out, the protocol share of the fee is routed out of
// the pool, and the reserves change by exactly what the module account
// gained or lost for this pool.
func (k Keeper) settleSwap(ctx sdk.Context, pool ammtypes.Pool, inIsA bool, sender sdk.AccAddress, q swapQuote, params ammtypes.Params) error {
	denomIn, denomOut := pool.TokenA, pool.TokenB
	if !inIsA {
		denomIn, denomOut = pool.TokenB, pool.TokenA
	}
	amountIn, amountOut := q.amountInInt(), q.amountOutInt()

	cut := math.ZeroInt()
	feeOn := protocolFeeOn(ctx)
	if feeOn {
		cut = protocolCut(amountIn, q.feePaidInt(), params.ProtocolFeeBps)
	}

	// Book first, so an amount that would not fit a reserve fails before any
	// coin moves.
	reserveIn, reserveOut := pool.ReserveA, pool.ReserveB
	if !inIsA {
		reserveIn, reserveOut = pool.ReserveB, pool.ReserveA
	}
	newIn := new(big.Int).Add(reserveIn.BigInt(), q.amountIn)
	newIn.Sub(newIn, cut.BigInt())
	newOut := new(big.Int).Sub(reserveOut.BigInt(), q.amountOut)
	if !fitsAmount(newIn) || newOut.Sign() <= 0 {
		return ammtypes.ErrInvalidAmount
	}
	if inIsA {
		pool.ReserveA, pool.ReserveB = math.NewIntFromBigInt(newIn), math.NewIntFromBigInt(newOut)
	} else {
		pool.ReserveB, pool.ReserveA = math.NewIntFromBigInt(newIn), math.NewIntFromBigInt(newOut)
	}

	if err := k.bank.SendCoinsFromAccountToModule(ctx, sender, ammtypes.ModuleName, sdk.NewCoins(sdk.NewCoin(denomIn, amountIn))); err != nil {
		return err
	}
	if err := k.bank.SendCoinsFromModuleToAccount(ctx, ammtypes.ModuleName, sender, sdk.NewCoins(sdk.NewCoin(denomOut, amountOut))); err != nil {
		return err
	}
	if err := k.routeProtocolFee(ctx, denomIn, cut); err != nil {
		return err
	}
	if err := k.writePool(ctx, pool); err != nil {
		return err
	}

	attrs := []sdk.Attribute{
		sdk.NewAttribute(ammtypes.AttrKeyPoolID, fmt.Sprintf("%d", pool.ID)),
		sdk.NewAttribute(ammtypes.AttrKeySender, sender.String()),
		sdk.NewAttribute(ammtypes.AttrKeyDenomIn, denomIn),
		sdk.NewAttribute(ammtypes.AttrKeyDenomOut, denomOut),
		sdk.NewAttribute(ammtypes.AttrKeyAmountIn, amountIn.String()),
		sdk.NewAttribute(ammtypes.AttrKeyAmountOut, amountOut.String()),
		sdk.NewAttribute(ammtypes.AttrKeyFeeBps, fmt.Sprintf("%d", params.SwapFeeBps)),
	}
	if feeOn {
		attrs = append(attrs,
			sdk.NewAttribute(ammtypes.AttrKeyProtocolFee, cut.String()),
			sdk.NewAttribute(ammtypes.AttrKeyProtocolFeeBps, fmt.Sprintf("%d", params.ProtocolFeeBps)),
		)
	}
	ctx.EventManager().EmitEvent(sdk.NewEvent(ammtypes.EventTypeSwap, attrs...))
	return nil
}

// chargeSolveGas charges the StableSwap Newton solves a swap ran.
func (k Keeper) chargeSolveGas(ctx sdk.Context, solves int) {
	if solves > 0 {
		ctx.GasMeter().ConsumeGas(uint64(solves)*StableSwapSolveGas, "amm stableswap solve")
	}
}

// ----- max_swap_impact_bps -----

// enforceImpactCap refuses a swap whose execution price falls more than
// max_swap_impact_bps below the reference price (zero disables the cap).
//
//  1. Every swap is measured against the pool's marginal price just before
//     it, on the curve it trades on: a single trade cannot move the price
//     further than the cap. This is not a defence against manipulation;
//     splitting a trade gets around it by design.
//  2. A swap whose caller set no bound (exact-in with min_out 0, exact-out
//     with max_in covering the whole input reserve) is also measured against
//     the price the pool had when it was first swapped in this block. A trade
//     placed in front of it in the same block (a sandwich) moves the price
//     against that reference, so the unprotected trade is refused rather than
//     filled at whatever price was left.
func (k Keeper) enforceImpactCap(ctx sdk.Context, pool ammtypes.Pool, inIsA bool, q swapQuote, params ammtypes.Params, unbounded, exactOut bool) error {
	if !impactCapOn(ctx) || params.MaxSwapImpactBps == 0 {
		return nil
	}
	capBps := params.MaxSwapImpactBps
	dxEff := effectiveDxAfter(q, exactOut)
	tol := impactTolerance(pool)

	num, den := marginalPrice(pool, q.x, q.y, q.d)
	if !withinImpactCap(num, den, dxEff, q.amountOut, tol, capBps) {
		return errors.Wrapf(ammtypes.ErrPriceImpactExceeded, "impact %d bps over the pool price, cap %d bps",
			impactBps(num, den, dxEff, q.amountOut), capBps)
	}

	ref := k.blockOpenReserves(ctx, pool)
	if !unbounded {
		return nil
	}
	rx, ry := ref.ReserveA.BigInt(), ref.ReserveB.BigInt()
	if !inIsA {
		rx, ry = ry, rx
	}
	if rx.Cmp(q.x) == 0 && ry.Cmp(q.y) == 0 {
		return nil // first swap in the block: already measured above
	}
	var rd *big.Int
	if pool.Type == ammtypes.PoolTypeStableSwap {
		rd = stableD(rx, ry, pool.AmplificationCoefficient)
		k.chargeSolveGas(ctx, 1)
		if rd == nil {
			return ammtypes.ErrInvalidPool
		}
	}
	num, den = marginalPrice(pool, rx, ry, rd)
	if !withinImpactCap(num, den, dxEff, q.amountOut, tol, capBps) {
		return errors.Wrapf(ammtypes.ErrPriceImpactExceeded, "impact %d bps over the block-open pool price with no slippage bound, cap %d bps",
			impactBps(num, den, dxEff, q.amountOut), capBps)
	}
	return nil
}

// effectiveDxAfter is the curve input the impact is measured on. Exact-output
// rounds its input up twice (the curve amount and the gross-up for the fee),
// so one unit is taken back before measuring.
func effectiveDxAfter(q swapQuote, exactOut bool) *big.Int {
	d := new(big.Int).Set(q.dxAfter)
	if exactOut && d.Cmp(big.NewInt(1)) > 0 {
		d.Sub(d, big.NewInt(1))
	}
	return d
}

// blockRef is the pool's reserves as they were before its first swap in a block.
type blockRef struct {
	Height   int64    `json:"height"`
	ReserveA math.Int `json:"reserve_a"`
	ReserveB math.Int `json:"reserve_b"`
}

func blockRefKey(poolID uint64) []byte {
	return append(append([]byte{}, ammtypes.BlockRefPricePrefix...), u64Bytes(poolID)...)
}

// blockOpenReserves returns the pool's reserves before its first swap in the
// current block, recording the current ones if this is that first swap. One
// record per pool, overwritten at most once per block; it is never exported
// (a chain started from an export begins a new block anyway).
func (k Keeper) blockOpenReserves(ctx sdk.Context, pool ammtypes.Pool) blockRef {
	st := k.store(ctx)
	key := blockRefKey(pool.ID)
	if bz := st.Get(key); len(bz) > 0 {
		var ref blockRef
		if err := json.Unmarshal(bz, &ref); err == nil && ref.Height == ctx.BlockHeight() &&
			!ref.ReserveA.IsNil() && !ref.ReserveB.IsNil() {
			return ref
		}
	}
	ref := blockRef{Height: ctx.BlockHeight(), ReserveA: pool.ReserveA, ReserveB: pool.ReserveB}
	bz, err := json.Marshal(ref)
	if err == nil {
		st.Set(key, bz)
	}
	return ref
}

// ----- Quotes -----

// quoteExactInGated is QuoteExactIn from the v3.2.2 plan height: the swap
// handler's pricing, including its impact-cap refusal, so a quote never
// promises what the handler would refuse.
func (k Keeper) quoteExactInGated(ctx sdk.Context, p ammtypes.Pool, denomIn string, amountIn math.Int) (swapQuote, uint32, error) {
	denomOut, err := counterDenom(p, denomIn)
	if err != nil {
		return swapQuote{}, 0, err
	}
	inIsA, _ := pairSides(p, denomIn, denomOut)
	params := k.GetParams(ctx)
	q, err := quoteExactInV2(p, inIsA, amountIn, params.SwapFeeBps)
	k.chargeSolveGas(ctx, q.solves)
	if err != nil {
		return swapQuote{}, 0, err
	}
	return q, k.quoteImpact(ctx, p, q, params, false), nil
}

// quoteExactOutGated is QuoteExactOut from the v3.2.2 plan height. StableSwap
// pools get a real quote from the stable inverse.
func (k Keeper) quoteExactOutGated(ctx sdk.Context, p ammtypes.Pool, denomOut string, amountOut math.Int) (swapQuote, uint32, error) {
	denomIn, err := counterDenom(p, denomOut)
	if err != nil {
		return swapQuote{}, 0, err
	}
	inIsA, _ := pairSides(p, denomIn, denomOut)
	params := k.GetParams(ctx)
	q, err := quoteExactOutV2(p, inIsA, amountOut, params.SwapFeeBps)
	k.chargeSolveGas(ctx, q.solves)
	if err != nil {
		return swapQuote{}, 0, err
	}
	return q, k.quoteImpact(ctx, p, q, params, true), nil
}

// quoteImpact is the quoted trade's impact over the pool price in bps.
func (k Keeper) quoteImpact(_ sdk.Context, p ammtypes.Pool, q swapQuote, _ ammtypes.Params, exactOut bool) uint32 {
	num, den := marginalPrice(p, q.x, q.y, q.d)
	return impactBps(num, den, effectiveDxAfter(q, exactOut), q.amountOut)
}

// quoteImpactRefusal is the error a swap handler would return for the quoted
// trade on the per-trade impact check, or nil.
func (k Keeper) quoteImpactRefusal(ctx sdk.Context, p ammtypes.Pool, q swapQuote, params ammtypes.Params, exactOut bool) error {
	if !impactCapOn(ctx) || params.MaxSwapImpactBps == 0 {
		return nil
	}
	num, den := marginalPrice(p, q.x, q.y, q.d)
	dxEff := effectiveDxAfter(q, exactOut)
	if withinImpactCap(num, den, dxEff, q.amountOut, impactTolerance(p), params.MaxSwapImpactBps) {
		return nil
	}
	return errors.Wrapf(ammtypes.ErrPriceImpactExceeded, "impact %d bps over the pool price, cap %d bps",
		impactBps(num, den, dxEff, q.amountOut), params.MaxSwapImpactBps)
}

// QuoteExactInWithImpact is QuoteExactIn plus the trade's price impact over the
// pool's current marginal price, in basis points. From the v3.2.2 plan height
// only; below it the impact is reported as 0.
func (k Keeper) QuoteExactInWithImpact(ctx sdk.Context, poolID uint64, denomIn string, amountIn math.Int) (math.Int, math.Int, uint32, error) {
	if !swapIntegrityOn(ctx) {
		out, fee, err := k.QuoteExactIn(ctx, poolID, denomIn, amountIn)
		return out, fee, 0, err
	}
	p, ok := k.GetPool(ctx, poolID)
	if !ok {
		return math.ZeroInt(), math.ZeroInt(), 0, ammtypes.ErrPoolNotFound
	}
	q, impact, err := k.quoteExactInGated(ctx, p, denomIn, amountIn)
	if err != nil {
		return math.ZeroInt(), math.ZeroInt(), 0, err
	}
	if err := k.quoteImpactRefusal(ctx, p, q, k.GetParams(ctx), false); err != nil {
		return math.ZeroInt(), math.ZeroInt(), impact, err
	}
	return q.amountOutInt(), q.feePaidInt(), impact, nil
}

// QuoteExactOutWithImpact is QuoteExactOut plus the trade's price impact.
func (k Keeper) QuoteExactOutWithImpact(ctx sdk.Context, poolID uint64, denomOut string, amountOut math.Int) (math.Int, math.Int, uint32, error) {
	if !swapIntegrityOn(ctx) {
		in, fee, err := k.QuoteExactOut(ctx, poolID, denomOut, amountOut)
		return in, fee, 0, err
	}
	p, ok := k.GetPool(ctx, poolID)
	if !ok {
		return math.ZeroInt(), math.ZeroInt(), 0, ammtypes.ErrPoolNotFound
	}
	q, impact, err := k.quoteExactOutGated(ctx, p, denomOut, amountOut)
	if err != nil {
		return math.ZeroInt(), math.ZeroInt(), 0, err
	}
	if err := k.quoteImpactRefusal(ctx, p, q, k.GetParams(ctx), true); err != nil {
		return math.ZeroInt(), math.ZeroInt(), impact, err
	}
	return q.amountInInt(), q.feePaidInt(), impact, nil
}
