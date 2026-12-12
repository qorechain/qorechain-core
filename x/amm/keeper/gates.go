package keeper

import (
	"context"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
	protocolpooltypes "github.com/cosmos/cosmos-sdk/x/protocolpool/types"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
	burntypes "github.com/qorechain/qorechain-core/x/burn/types"
)

// Behaviour switches for the v3.2.2 AMM fixes. The application wires each one
// to the protocol-feature record (app/deps_gates.go), so every node flips at
// the v3.2.2 plan height and blocks below it replay the historical code.
//
// A nil switch means ON. These switches close fund-draining bugs, so a build
// or test harness that forgets the wiring gets the fixed behaviour, never the
// drain. Only the application, which always wires them, can see them off.
var (
	// SwapIntegrityEnabled: both swap handlers bind the two denominations to
	// the pool, SwapExactOut prices StableSwap pools with the stable invariant,
	// and the solver cannot overflow (feature amm-swap-integrity).
	SwapIntegrityEnabled func(ctx sdk.Context) bool
	// ProtocolFeeEnabled: the protocol share of the swap fee leaves the pool,
	// and the pool creation fee is recorded as an AMM burn (amm-protocol-fee).
	ProtocolFeeEnabled func(ctx sdk.Context) bool
	// SwapImpactCapEnabled: max_swap_impact_bps is enforced (amm-swap-impact-cap).
	SwapImpactCapEnabled func(ctx sdk.Context) bool
	// SendEnabledGateEnabled: pool creation, liquidity and swaps are refused
	// when a coin they would move has sending disabled in x/bank
	// (amm-respects-send-enabled, v3.2.8).
	SendEnabledGateEnabled func(ctx sdk.Context) bool
	// StablePoolEqualDecimalsEnabled: a stable_swap pool is refused at creation
	// when both denominations have known decimals (bank metadata) and they
	// differ (amm-stable-pool-equal-decimals, v3.2.9).
	StablePoolEqualDecimalsEnabled func(ctx sdk.Context) bool
)

// Hooks into x/burn, wired by the application. The AMM keeper does not hold
// the burn keeper; the public factory signature stays as it is.
var (
	// RecordProtocolFee tells x/burn that `amount` uqor of what now sits in
	// the fee collector is an AMM protocol fee, so its burned part is recorded
	// under BurnSourceAMM when the block's fees are split. Nil: the coins still
	// flow through the ordinary fee split, recorded as gas fees.
	RecordProtocolFee func(ctx sdk.Context, amount math.Int) error
	// BurnPoolCreationFee burns `amount` uqor that the AMM has moved to the
	// burn module account, recording it under BurnSourceAMM. Nil: the AMM
	// burns the fee itself, as before the switch.
	BurnPoolCreationFee func(ctx sdk.Context, amount math.Int) error
)

func gateOn(g func(sdk.Context) bool, ctx sdk.Context) bool { return g == nil || g(ctx) }

func swapIntegrityOn(ctx sdk.Context) bool { return gateOn(SwapIntegrityEnabled, ctx) }
func protocolFeeOn(ctx sdk.Context) bool   { return gateOn(ProtocolFeeEnabled, ctx) }
func impactCapOn(ctx sdk.Context) bool     { return gateOn(SwapImpactCapEnabled, ctx) }
func sendEnabledGateOn(ctx sdk.Context) bool {
	return gateOn(SendEnabledGateEnabled, ctx)
}
func stablePoolEqualDecimalsOn(ctx sdk.Context) bool {
	return gateOn(StablePoolEqualDecimalsEnabled, ctx)
}

// denomMetadataReader is the x/bank call that returns a denom's metadata. The
// SDK's BaseKeeper implements it.
type denomMetadataReader interface {
	GetDenomMetaData(ctx context.Context, denom string) (banktypes.Metadata, bool)
}

// denomDecimals returns the number of decimals of a denom from its bank
// metadata: the exponent of the unit named as the display unit. It reports
// false when the denom has no metadata or the display unit is not among its
// units, i.e. when the decimals are not known.
func denomDecimals(md banktypes.Metadata) (uint32, bool) {
	if md.Display == "" {
		return 0, false
	}
	for _, u := range md.DenomUnits {
		if u != nil && u.Denom == md.Display {
			return u.Exponent, true
		}
	}
	return 0, false
}

// requireStableDecimalsMatch refuses a stable_swap pool whose two denoms both
// have known decimals that differ: the StableSwap invariant
// runs on base units, so it would price 1 base unit of a 6-decimal coin
// against 1 base unit of an 18-decimal one and the pool would trade far from
// the 1:1 its depositor meant, at the passive liquidity providers' expense.
// Pairs whose decimals are not both known are created as before. A bank
// keeper that cannot read metadata refuses (fail closed). Below the switch
// nothing is read, so no gas is charged.
func (k Keeper) requireStableDecimalsMatch(ctx sdk.Context, denomA, denomB string) error {
	if !stablePoolEqualDecimalsOn(ctx) {
		return nil
	}
	reader, ok := k.bank.(denomMetadataReader)
	if !ok {
		return ammtypes.ErrInvalidParams.Wrap("the bank keeper cannot report denom metadata; stable_swap pool refused")
	}
	mdA, okA := reader.GetDenomMetaData(ctx, denomA)
	mdB, okB := reader.GetDenomMetaData(ctx, denomB)
	if !okA || !okB {
		return nil
	}
	decA, knownA := denomDecimals(mdA)
	decB, knownB := denomDecimals(mdB)
	if !knownA || !knownB || decA == decB {
		return nil
	}
	return ammtypes.ErrInvalidParams.Wrapf(
		"a stable_swap pool needs denoms of equal decimals: %s has %d, %s has %d; use a constant_product pool",
		denomA, decA, denomB, decB)
}

// sendEnabledChecker is the x/bank call that says whether coins of a denom
// may be transferred. The SDK's BaseKeeper implements it.
type sendEnabledChecker interface {
	IsSendEnabledCoins(ctx context.Context, coins ...sdk.Coin) error
}

// requireSendEnabled refuses an AMM operation that would move a coin of a
// denom whose transfers are disabled in x/bank. The module-account helpers the
// AMM moves coins with do not consult that setting (only MsgSend and
// MsgMultiSend do), so the AMM checks it itself. Every denom of the pool is
// checked, on both legs: a swap moves one in and the other out, liquidity
// moves both. A bank keeper that cannot answer refuses (fail closed). Below
// the switch nothing is read, so no gas is charged.
func (k Keeper) requireSendEnabled(ctx sdk.Context, denoms ...string) error {
	if !sendEnabledGateOn(ctx) {
		return nil
	}
	checker, ok := k.bank.(sendEnabledChecker)
	if !ok {
		return banktypes.ErrSendDisabled.Wrap("the bank keeper cannot report whether sending is enabled")
	}
	coins := make([]sdk.Coin, 0, len(denoms))
	for _, d := range denoms {
		coins = append(coins, sdk.Coin{Denom: d, Amount: math.ZeroInt()})
	}
	return checker.IsSendEnabledCoins(ctx, coins...)
}

// burnPoolCreationFee burns the pool creation fee, which CreatePool has already
// pulled into the AMM module account. Below the amm-protocol-fee switch it is
// the historical direct burn. From it, the fee goes through x/burn so the burn
// statistics show it under BurnSourceAMM; if x/burn refuses (for example its
// params are disabled) the direct burn runs instead, so pool creation never
// depends on the burn module's switch.
func (k Keeper) burnPoolCreationFee(ctx sdk.Context, fee sdk.Coin) error {
	coins := sdk.NewCoins(fee)
	if !protocolFeeOn(ctx) || BurnPoolCreationFee == nil || fee.Denom != burntypes.BondDenom {
		return k.bank.BurnCoins(ctx, ammtypes.ModuleName, coins)
	}
	cacheCtx, write := ctx.CacheContext()
	if err := k.bank.SendCoinsFromModuleToModule(cacheCtx, ammtypes.ModuleName, burntypes.ModuleName, coins); err == nil {
		if err := BurnPoolCreationFee(cacheCtx, fee.Amount); err == nil {
			write()
			return nil
		}
	}
	return k.bank.BurnCoins(ctx, ammtypes.ModuleName, coins)
}

// protocolCut is the protocol share of a swap's fee: amountIn * protocol_fee_bps
// / 10000, rounded down, and never more than the fee the trader actually paid.
// Params.Validate keeps protocol_fee_bps <= swap_fee_bps, so the cut comes out
// of the fee and the pool invariant still grows by the liquidity providers'
// share.
func protocolCut(amountIn, feePaid math.Int, protocolFeeBps uint32) math.Int {
	if protocolFeeBps == 0 || !feePaid.IsPositive() {
		return math.ZeroInt()
	}
	cut := amountIn.Mul(math.NewIntFromUint64(uint64(protocolFeeBps))).QuoRaw(bps)
	if cut.GT(feePaid) {
		cut = feePaid
	}
	return cut
}

// routeProtocolFee moves the protocol share of a swap fee out of the AMM module
// account, which holds every pool's reserves, to where it belongs:
//
//   - uqor goes to the fee collector, where x/burn splits it with the block's
//     other fees (burn, treasury, light nodes, validators and delegators)
//     exactly once, and records the burned part under BurnSourceAMM;
//   - any other denomination goes to the community pool, so an arbitrary
//     token paired in a pool never becomes part of every delegator's rewards.
func (k Keeper) routeProtocolFee(ctx sdk.Context, denom string, cut math.Int) error {
	if !cut.IsPositive() {
		return nil
	}
	coins := sdk.NewCoins(sdk.NewCoin(denom, cut))
	if denom != burntypes.BondDenom {
		return k.bank.SendCoinsFromModuleToModule(ctx, ammtypes.ModuleName, protocolpooltypes.ModuleName, coins)
	}
	if err := k.bank.SendCoinsFromModuleToModule(ctx, ammtypes.ModuleName, authtypes.FeeCollectorName, coins); err != nil {
		return err
	}
	if RecordProtocolFee != nil {
		return RecordProtocolFee(ctx, cut)
	}
	return nil
}
