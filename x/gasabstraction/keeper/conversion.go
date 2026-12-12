package keeper

import (
	"context"
	"fmt"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
	"github.com/qorechain/qorechain-core/x/gasabstraction/types"
	"github.com/qorechain/qorechain-core/x/govauth"
)

// RefillIntervalBlocks is how often the float swaps the fee tokens it has
// taken back into the native denom.
const RefillIntervalBlocks = 100

// FloatAddress is the gas abstraction module account, which holds the float.
func FloatAddress() sdk.AccAddress { return authtypes.NewModuleAddress(types.ModuleName) }

// refillAddress is where the float's refill swap runs. The float is a module
// account and, like every module account, blocked from receiving ordinary
// sends, so x/amm could not pay a swap's output to it. The tokens therefore
// pass through this derived address (no key exists for it) inside one cached
// context: float -> refill address -> pool -> refill address -> float. Only
// the swap's own output is moved back, so anything else sent to this address
// stays where it is.
func refillAddress() sdk.AccAddress { return authtypes.NewModuleAddress(types.ModuleName + "/refill") }

// EndBlock refills the float: every RefillIntervalBlocks blocks, the foreign
// fee tokens it holds are swapped back to the native denom through the token's
// own x/amm pool, at no worse than the guarded average price less the token's
// max_deviation_bps. A swap that cannot meet that is not made and the tokens
// stay for the next interval. No-op below the fee conversion switch.
func (k Keeper) EndBlock(ctx sdk.Context) error {
	if !conversionEnabled(ctx) || ctx.BlockHeight()%RefillIntervalBlocks != 0 {
		return nil
	}
	d := k.Deps()
	if d.Bank == nil || d.AMM == nil {
		return nil
	}
	cfg := k.GetConfig(ctx)
	float := FloatAddress()
	for _, tok := range cfg.AcceptedTokens {
		if tok.PriceSource != types.PriceSourceAMMTWAP || tok.Denom == cfg.NativeDenom {
			continue
		}
		bal := d.Bank.GetBalance(ctx, float, tok.Denom).Amount
		if !bal.IsPositive() {
			continue
		}
		out, err := k.refill(ctx, d, cfg, tok, bal)
		result := "swapped"
		if err != nil {
			result = err.Error()
			k.logger.Info("gas abstraction float refill skipped", "denom", tok.Denom, "reason", result)
		}
		ctx.EventManager().EmitEvent(sdk.NewEvent(types.EventTypeFloatRefill,
			sdk.NewAttribute(types.AttributeKeyPaid, sdk.NewCoin(tok.Denom, bal).String()),
			sdk.NewAttribute(types.AttributeKeyNative, fmt.Sprintf("%s%s", out, cfg.NativeDenom)),
			sdk.NewAttribute(types.AttributeKeyResult, result),
		))
	}
	return nil
}

func (k Keeper) refill(ctx sdk.Context, d types.ConversionDeps, cfg types.GasAbstractionConfig, tok types.AcceptedFeeToken, bal math.Int) (out math.Int, err error) {
	// This runs in EndBlock, where a panic halts the chain. The bank keeper
	// panics if the float's address holds something other than its module
	// account; that must cost a skipped refill, not a halt. The cached
	// context below is simply discarded.
	defer func() {
		if r := recover(); r != nil {
			out, err = math.ZeroInt(), fmt.Errorf("refill aborted: %v", r)
		}
	}()
	rate, err := types.ResolveRate(ctx, cfg, tok, d.AMM)
	if err != nil {
		return math.ZeroInt(), err
	}
	keep := math.LegacyNewDec(int64(10_000 - tok.MaxDeviationBps)).QuoInt64(10_000)
	minOut := math.LegacyNewDecFromInt(bal).Mul(rate).Mul(keep).TruncateInt()
	if !minOut.IsPositive() {
		return math.ZeroInt(), fmt.Errorf("balance too small to swap")
	}

	cctx, write := ctx.CacheContext()
	relay := refillAddress()
	in := sdk.NewCoins(sdk.NewCoin(tok.Denom, bal))
	if err := d.Bank.SendCoinsFromModuleToAccount(cctx, types.ModuleName, relay, in); err != nil {
		return math.ZeroInt(), err
	}
	out, err = d.AMM.SwapExactIn(cctx, ammtypes.MsgSwapExactIn{
		Sender:   relay.String(),
		PoolID:   tok.PoolID,
		TokenIn:  sdk.NewCoin(tok.Denom, bal),
		DenomOut: cfg.NativeDenom,
		MinOut:   minOut,
	})
	if err != nil {
		return math.ZeroInt(), err
	}
	if err := d.Bank.SendCoinsFromAccountToModule(cctx, relay, types.ModuleName,
		sdk.NewCoins(sdk.NewCoin(cfg.NativeDenom, out))); err != nil {
		return math.ZeroInt(), err
	}
	write()
	return out, nil
}

// ---- Msg service ----

type msgServer struct{ k Keeper }

// NewMsgServerImpl returns the gasabstraction Msg service implementation.
func NewMsgServerImpl(k Keeper) types.MsgServer { return &msgServer{k: k} }

var _ types.MsgServer = (*msgServer)(nil)

// UpdateConfig replaces the configuration. Governance-only, and only once fee
// conversion is switched on. This is the only way to add a real fee token and
// open conversion (a positive block_conversion_cap); SetConfig validates it.
func (s msgServer) UpdateConfig(goCtx context.Context, msg *types.MsgUpdateConfig) (*types.MsgUpdateConfigResponse, error) {
	if msg == nil {
		return nil, fmt.Errorf("nil message")
	}
	if err := govauth.Assert(msg.Authority); err != nil {
		return nil, err
	}
	ctx := sdk.UnwrapSDKContext(goCtx)
	if !conversionEnabled(ctx) {
		return nil, types.ErrGasAbstractionOff.Wrap("config updates are not enabled at this height")
	}
	cfg := msg.Config.ToConfig()
	// The native denom is what every fee path, the fee collector and the
	// float are denominated in. A proposal that changed it would send every
	// ordinary uqor fee down the conversion path, where it is refused, and
	// no further transaction (including the proposal to undo it) could pay
	// its fee.
	if cur := s.k.GetConfig(ctx).NativeDenom; cfg.NativeDenom != cur {
		return nil, types.ErrUnsupportedDenom.Wrapf("native_denom is %s and cannot be changed", cur)
	}
	if err := s.k.SetConfig(ctx, cfg); err != nil {
		return nil, err
	}
	ctx.EventManager().EmitEvent(sdk.NewEvent("gas_abstraction_config_updated",
		sdk.NewAttribute("accepted_tokens", fmt.Sprintf("%d", len(cfg.AcceptedTokens))),
		sdk.NewAttribute("block_conversion_cap", cfg.BlockConversionCap),
	))
	return &types.MsgUpdateConfigResponse{}, nil
}

// FundFloat moves native tokens from the sender into the float.
func (s msgServer) FundFloat(goCtx context.Context, msg *types.MsgFundFloat) (*types.MsgFundFloatResponse, error) {
	if msg == nil {
		return nil, fmt.Errorf("nil message")
	}
	ctx := sdk.UnwrapSDKContext(goCtx)
	if !conversionEnabled(ctx) {
		return nil, types.ErrGasAbstractionOff.Wrap("the conversion float is not enabled at this height")
	}
	cfg := s.k.GetConfig(ctx)
	if msg.Amount.Denom != cfg.NativeDenom || !msg.Amount.IsPositive() {
		return nil, types.ErrUnsupportedDenom.Wrapf("the float is funded in %s", cfg.NativeDenom)
	}
	sender, err := sdk.AccAddressFromBech32(msg.Sender)
	if err != nil {
		return nil, err
	}
	bank := s.k.Deps().Bank
	if bank == nil {
		return nil, types.ErrGasAbstractionOff.Wrap("bank keeper not wired")
	}
	if err := bank.SendCoinsFromAccountToModule(ctx, sender, types.ModuleName, sdk.NewCoins(msg.Amount)); err != nil {
		return nil, err
	}
	ctx.EventManager().EmitEvent(sdk.NewEvent("gas_abstraction_float_funded",
		sdk.NewAttribute("sender", msg.Sender),
		sdk.NewAttribute("amount", msg.Amount.String()),
	))
	return &types.MsgFundFloatResponse{}, nil
}

// ---- Query service ----

type queryServer struct{ k Keeper }

// NewQueryServer returns the gasabstraction Query service implementation.
func NewQueryServer(k Keeper) types.QueryServer { return queryServer{k: k} }

var _ types.QueryServer = queryServer{}

func (q queryServer) Config(goCtx context.Context, _ *types.QueryConfigRequest) (*types.QueryConfigResponse, error) {
	cfg := q.k.GetConfig(sdk.UnwrapSDKContext(goCtx))
	return &types.QueryConfigResponse{Config: types.FeeConfigFrom(cfg)}, nil
}

func (q queryServer) ConversionRate(goCtx context.Context, req *types.QueryConversionRateRequest) (*types.QueryConversionRateResponse, error) {
	if req == nil || req.Denom == "" {
		return nil, types.ErrUnsupportedDenom.Wrap("denom is required")
	}
	ctx := sdk.UnwrapSDKContext(goCtx)
	cfg := q.k.GetConfig(ctx)
	resp := &types.QueryConversionRateResponse{Denom: req.Denom}
	if req.Denom == cfg.NativeDenom {
		resp.Rate, resp.EffectiveRate, resp.Usable = "1.000000000000000000", "1.000000000000000000", true
		return resp, nil
	}
	tok, ok := cfg.Token(req.Denom)
	if !ok {
		resp.Reason = "not accepted for fee payment"
		return resp, nil
	}
	resp.PriceSource = tok.PriceSource
	// From the pool-type pricing switch the fee path refuses pools that are
	// not constant_product; the query says so too. The quote for an amount
	// is not part of this answer: it depends on the fee paid.
	resolve := types.ResolveRate
	if poolTypePricing(ctx) {
		resolve = types.ResolveFeeRate
	}
	rate, err := resolve(ctx, cfg, tok, q.k.Deps().AMM)
	if err != nil {
		resp.Reason = err.Error()
		return resp, nil
	}
	resp.Rate = rate.String()
	resp.EffectiveRate = rate.Mul(math.LegacyNewDec(int64(10_000 - cfg.PremiumBps)).QuoInt64(10_000)).String()
	switch {
	case !conversionEnabled(ctx):
		resp.Reason = "fee conversion is not enabled at this height"
	case !cfg.Enabled:
		resp.Reason = "gas abstraction is disabled"
	case !cfg.BlockCap().IsPositive():
		resp.Reason = "fee conversion is not open (block_conversion_cap is zero)"
	default:
		resp.Usable = true
	}
	return resp, nil
}

func (q queryServer) Float(goCtx context.Context, _ *types.QueryFloatRequest) (*types.QueryFloatResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	cfg := q.k.GetConfig(ctx)
	resp := &types.QueryFloatResponse{
		Address:   FloatAddress().String(),
		BlockUsed: q.k.BlockConversionUsed(ctx).String(),
		BlockCap:  cfg.BlockCap().String(),
	}
	if b := q.k.Deps().Bank; b != nil {
		resp.Balances = b.GetAllBalances(ctx, FloatAddress())
	}
	return resp, nil
}
