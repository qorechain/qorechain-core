package keeper

import (
	"context"
	"encoding/json"
	"fmt"

	"cosmossdk.io/log"
	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"

	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/inflation/types"
)

// BankKeeper defines the expected bank keeper interface for the inflation module.
type BankKeeper interface {
	MintCoins(ctx context.Context, moduleName string, amounts sdk.Coins) error
	SendCoinsFromModuleToModule(ctx context.Context, senderModule, recipientModule string, amt sdk.Coins) error
	GetSupply(ctx context.Context, denom string) sdk.Coin
}

// Keeper manages the inflation module state.
type Keeper struct {
	cdc        codec.Codec
	storeKey   storetypes.StoreKey
	bankKeeper BankKeeper
	logger     log.Logger
	// authority is the only account allowed to change params. It is the gov
	// module account — computed rather than injected, because it is the same
	// value everywhere and threading it through the overlay factory signature
	// would touch both repos for no gain.
	authority string
}

// NewKeeper creates a new inflation keeper.
func NewKeeper(
	cdc codec.Codec,
	storeKey storetypes.StoreKey,
	bankKeeper BankKeeper,
	logger log.Logger,
) Keeper {
	return Keeper{
		cdc:        cdc,
		storeKey:   storeKey,
		bankKeeper: bankKeeper,
		logger:     logger.With("module", types.ModuleName),
		authority:  authtypes.NewModuleAddress(govtypes.ModuleName).String(),
	}
}

// Logger returns the module logger.
func (k Keeper) Logger() log.Logger { return k.logger }

// --- Params ---

// GetParams returns the inflation module parameters.
func (k Keeper) GetParams(ctx sdk.Context) types.Params {
	store := ctx.KVStore(k.storeKey)
	bz := store.Get(types.ParamsKey)
	if bz == nil {
		return types.DefaultParams()
	}
	var params types.Params
	if err := json.Unmarshal(bz, &params); err != nil {
		k.logger.Warn("failed to unmarshal inflation params, using defaults", "error", err)
		return types.DefaultParams()
	}
	return params
}

// SetParams stores the inflation module parameters.
func (k Keeper) SetParams(ctx sdk.Context, params types.Params) error {
	if err := params.Validate(); err != nil {
		return err
	}
	store := ctx.KVStore(k.storeKey)
	bz, err := json.Marshal(params)
	if err != nil {
		return err
	}
	store.Set(types.ParamsKey, bz)
	return nil
}

// --- Epoch Info ---

// GetEpochInfo returns the current epoch state.
func (k Keeper) GetEpochInfo(ctx sdk.Context) types.EpochInfo {
	store := ctx.KVStore(k.storeKey)
	bz := store.Get(types.CurrentEpochKey)
	if bz == nil {
		return types.DefaultEpochInfo()
	}
	var info types.EpochInfo
	if err := json.Unmarshal(bz, &info); err != nil {
		k.logger.Warn("failed to unmarshal epoch info, using defaults", "error", err)
		return types.DefaultEpochInfo()
	}
	return info
}

// setEpochInfo stores the epoch info.
func (k Keeper) setEpochInfo(ctx sdk.Context, info types.EpochInfo) error {
	store := ctx.KVStore(k.storeKey)
	bz, err := json.Marshal(info)
	if err != nil {
		return err
	}
	store.Set(types.CurrentEpochKey, bz)
	return nil
}

// --- Inflation Rate ---

// GetCurrentInflationRate finds the schedule tier for the current year.
// Walks the schedule and returns the last tier where tier.Year <= currentYear.
// If the current year exceeds all tiers, uses the last tier's rate (perpetual).
func (k Keeper) GetCurrentInflationRate(ctx sdk.Context) math.LegacyDec {
	params := k.GetParams(ctx)
	epochInfo := k.GetEpochInfo(ctx)

	if len(params.Schedule) == 0 {
		return math.LegacyZeroDec()
	}

	// Default to the first tier's rate
	rate := params.Schedule[0].InflationRate
	for _, tier := range params.Schedule {
		if tier.Year <= epochInfo.CurrentYear {
			rate = tier.InflationRate
		} else {
			break
		}
	}
	return rate
}

// --- Core Emission ---

// epochsPerYear is how many epochs the schedule assumes fit in a year. It is
// also the divisor for the annual rate, so if the real epoch cadence drifts
// from one per day the effective annual inflation drifts with it.
const epochsPerYear = int64(365)

// EpochScalingEnabled answers, per block and from chain state, whether
// schedule-mode emission is spread by epoch length. Unset or false is the
// historical formula. Wired by the application to the protocol-feature
// record so every node flips at the plan height.
var EpochScalingEnabled func(ctx sdk.Context) bool

// YearByEpochLengthEnabled answers, per block and from chain state, whether
// the schedule year advances after params.EpochsPerYear() epochs instead of
// after a fixed 365. Unset or false is the historical rule.
// For the mainnet epoch length of 43200 blocks both rules give 365, so the
// switch changes nothing there; it matters only for shorter or longer epochs.
var YearByEpochLengthEnabled func(ctx sdk.Context) bool

// yearBoundary reports whether the epoch just completed closes a schedule
// year. legacy is the divisor the historical code used at that call site,
// kept so a follower below the plan height computes the same year.
func yearBoundary(ctx sdk.Context, params types.Params, epoch, legacy uint64) bool {
	if epoch == 0 {
		return false
	}
	n := legacy
	if YearByEpochLengthEnabled != nil && YearByEpochLengthEnabled(ctx) {
		n = params.EpochsPerYear()
	}
	if n == 0 {
		n = 365
	}
	return epoch%n == 0
}

// MintEpochEmission mints new tokens when a new epoch begins and sends them
// to fee_collector for staking distribution.
func (k Keeper) MintEpochEmission(ctx sdk.Context) error {
	params := k.GetParams(ctx)
	if !params.Enabled {
		return nil
	}

	epochInfo := k.GetEpochInfo(ctx)

	// Check if current block triggers a new epoch
	if ctx.BlockHeight() < epochInfo.BlockStart+params.EpochLength {
		// From stakingtier-settle-work-bound a staking tier settlement too
		// large for one block continues here, in the blocks between epochs.
		// While emission is disabled a round waits, as every settlement does.
		if ContinueStakingBonus != nil && StakingBonusRoundPending != nil && StakingBonusRoundPending(ctx) {
			return k.continueStakingBonus(ctx, params, epochInfo)
		}
		return nil
	}

	// How much this epoch mints. In schedule mode it is a share of supply; in
	// fixed mode it is a constant. Either way it is clamped so that cumulative
	// minting never exceeds params.MaxTotalEmission — that clamp is what makes
	// an allocation a real ceiling instead of a target, independently of
	// block-time drift shifting how many epochs fit in a year.
	inflationRate := k.GetCurrentInflationRate(ctx)
	totalSupply := k.bankKeeper.GetSupply(ctx, "uqor").Amount
	scaled := EpochScalingEnabled != nil && EpochScalingEnabled(ctx)
	// v3.2.4: both switches are read off the gas meter and are false below
	// the plan height, where every line below runs exactly as before.
	targetOn := TargetAPYEnabled != nil && TargetAPYEnabled(ctx)
	tiersOn := StakingTiersEnabled != nil && StakingTiersEnabled(ctx) && SettleStakingBonus != nil
	var epochEmission math.Int
	if targetOn && params.Mode() == types.EmissionModeTargetAPY {
		epochEmission = k.targetAPYEmission(ctx, params, epochInfo)
	} else {
		epochEmission = params.EpochEmissionScaled(inflationRate, totalSupply, epochInfo.TotalMinted, scaled)
	}

	if !epochEmission.IsPositive() {
		// Nothing to mint (zero rate, or the cap is reached), but the epoch
		// still advances so the schedule keeps its cadence.
		//
		// Say so explicitly: a module that silently stops minting is
		// indistinguishable from a broken one when you are reading logs at
		// three in the morning.
		reason := "zero rate"
		if cap := params.EmissionCap(); cap.IsPositive() && epochInfo.TotalMinted.GTE(cap) {
			reason = "emission cap reached"
		}
		k.logger.Info("epoch produced no emission",
			"reason", reason,
			"mode", params.Mode(),
			"total_minted", epochInfo.TotalMinted.String(),
			"cap", params.EmissionCap().String(),
			"epoch", epochInfo.CurrentEpoch+1,
			"height", ctx.BlockHeight(),
		)
		epochInfo.CurrentEpoch++
		epochInfo.BlockStart = ctx.BlockHeight()
		if yearBoundary(ctx, params, epochInfo.CurrentEpoch, uint64(365)) {
			epochInfo.CurrentYear++
		}
		// The staking tier bonus settles at every epoch boundary, a base of
		// zero included: its own surplus may still fund it.
		if tiersOn {
			epochInfo.TotalMinted = epochInfo.TotalMinted.Add(
				k.settleStakingBonus(ctx, params, epochInfo.TotalMinted, math.ZeroInt()))
		}
		if targetOn {
			epochInfo.LastEpochTime = ctx.BlockTime().Unix()
		}
		if err := k.setEpochInfo(ctx, epochInfo); err != nil {
			return fmt.Errorf("failed to set epoch info: %w", err)
		}
		return nil
	}

	// Mint coins to inflation module account
	mintCoins := sdk.NewCoins(sdk.NewCoin("uqor", epochEmission))
	if err := k.bankKeeper.MintCoins(ctx, types.ModuleName, mintCoins); err != nil {
		return fmt.Errorf("failed to mint epoch emission: %w", err)
	}

	// Send minted coins to fee_collector for staking distribution
	if err := k.bankKeeper.SendCoinsFromModuleToModule(ctx, types.ModuleName, "fee_collector", mintCoins); err != nil {
		return fmt.Errorf("failed to send emission to fee_collector: %w", err)
	}

	// Update epoch info
	epochInfo.CurrentEpoch++
	epochInfo.BlockStart = ctx.BlockHeight()
	epochInfo.TotalMinted = epochInfo.TotalMinted.Add(epochEmission)

	// Check if year changed
	if yearBoundary(ctx, params, epochInfo.CurrentEpoch, uint64(epochsPerYear)) {
		epochInfo.CurrentYear++
	}

	// The staking tier bonus, after the base and against what the cap has
	// left once the base is counted: the base is never reduced for it.
	bonusEmission := math.ZeroInt()
	if tiersOn {
		bonusEmission = k.settleStakingBonus(ctx, params, epochInfo.TotalMinted, epochEmission)
		epochInfo.TotalMinted = epochInfo.TotalMinted.Add(bonusEmission)
	}
	if targetOn {
		epochInfo.LastEpochTime = ctx.BlockTime().Unix()
	}

	if err := k.setEpochInfo(ctx, epochInfo); err != nil {
		return fmt.Errorf("failed to set epoch info: %w", err)
	}

	k.logger.Info("minted epoch emission",
		"epoch", epochInfo.CurrentEpoch,
		"year", epochInfo.CurrentYear,
		"emission", epochEmission.String(),
		"total_minted", epochInfo.TotalMinted.String(),
		"inflation_rate", inflationRate.String(),
		"mode", params.Mode(),
		"cap", params.EmissionCap().String(),
		"height", ctx.BlockHeight(),
	)

	// Emit event
	attrs := []sdk.Attribute{
		sdk.NewAttribute("epoch", fmt.Sprintf("%d", epochInfo.CurrentEpoch)),
		sdk.NewAttribute("year", fmt.Sprintf("%d", epochInfo.CurrentYear)),
		sdk.NewAttribute("emission", epochEmission.String()),
		sdk.NewAttribute("inflation_rate", inflationRate.String()),
	}
	if tiersOn {
		attrs = append(attrs, sdk.NewAttribute("bonus_emission", bonusEmission.String()))
	}
	ctx.EventManager().EmitEvent(sdk.NewEvent("epoch_emission", attrs...))

	return nil
}

// --- v3.2.4: target_apy and the staking tier bonus ---

// TargetAPYEnabled answers, per block and from chain state, whether the
// target_apy emission mode is in force (FeatureInflationTargetAPY). Unset or
// false: the mode is never used and epoch times are not recorded.
var TargetAPYEnabled func(ctx sdk.Context) bool

// StakingTiersEnabled answers whether x/stakingtier's bonus settles at each
// epoch (FeatureStakingTiers). Unset or false: nothing is settled.
var StakingTiersEnabled func(ctx sdk.Context) bool

// BondedTokens and StakerReach are target_apy's inputs, wired by the
// application: the staking module's bonded tokens, and the share of a minted
// coin that reaches stakers through the fee split (x/burn validator_share +
// staker_share).
var (
	BondedTokens func(ctx sdk.Context) math.Int
	StakerReach  func(ctx sdk.Context) math.LegacyDec
)

// SettleStakingBonus is x/stakingtier's epoch settlement, wired by the
// application. It receives the base emission just minted, how much the cap
// still allows (when capped), the longest period to settle, and a function
// that mints into the stakingtier module account; it returns what it minted.
var SettleStakingBonus func(ctx sdk.Context, baseEmission, mintable math.Int, capped bool,
	maxPeriodSeconds int64, mint func(ctx sdk.Context, amount math.Int) error) (math.Int, error)

// StakingBonusRoundPending reports whether such a round is running. Wired by
// the application; it reads one key and is false below the switch.
var StakingBonusRoundPending func(ctx sdk.Context) bool

// ContinueStakingBonus advances x/stakingtier's settlement round when one is
// running over several blocks (stakingtier-settle-work-bound). Wired by the
// application; it does nothing, writes nothing and returns zero below that
// switch or without a round. It receives what the cap still allows and the
// same mint function as SettleStakingBonus, and returns what it minted.
var ContinueStakingBonus func(ctx sdk.Context, mintable math.Int, capped bool,
	mint func(ctx sdk.Context, amount math.Int) error) (math.Int, error)

// continueStakingBonus runs one step of a running staking tier settlement in
// a block that is not an epoch boundary, under the same rules as
// settleStakingBonus: a failure is logged and the step discarded (it is
// retried next block), a step that mints over the cap is discarded, and what
// it minted counts against the cap.
func (k Keeper) continueStakingBonus(ctx sdk.Context, params types.Params, epochInfo types.EpochInfo) error {
	remaining, capped := params.RemainingCap(epochInfo.TotalMinted)
	cacheCtx, write := ctx.CacheContext()
	minted, err := ContinueStakingBonus(cacheCtx, remaining, capped, k.mintStakingBonus)
	if err != nil {
		k.logger.Error("staking tier bonus round step failed", "error", err, "height", ctx.BlockHeight())
		return nil
	}
	if minted.IsNil() || minted.IsNegative() {
		minted = math.ZeroInt()
	}
	if capped && minted.GT(remaining) {
		k.logger.Error("staking tier bonus round minted over the cap; discarded",
			"minted", minted.String(), "remaining", remaining.String())
		return nil
	}
	write()
	if !minted.IsPositive() {
		return nil
	}
	epochInfo.TotalMinted = epochInfo.TotalMinted.Add(minted)
	if err := k.setEpochInfo(ctx, epochInfo); err != nil {
		return fmt.Errorf("failed to set epoch info: %w", err)
	}
	return nil
}

// stakingTierModule is the account the bonus is minted into.
const stakingTierModule = "stakingtier"

// maxEpochPeriod is the longest an epoch is taken to last for target_apy and
// the bonus: twice its nominal length. An epoch boundary normally comes one
// epoch after the previous one; after a long halt, or with emission disabled
// for a while, the next epoch is not sized by the whole gap.
func maxEpochPeriod(params types.Params) int64 {
	return 2 * params.NominalEpochSeconds()
}

// epochSeconds is how long the epoch now ending took, by block time, bounded
// by maxEpochPeriod. The first epoch after the switch has no recorded start
// time and is taken at its nominal length.
func epochSeconds(ctx sdk.Context, params types.Params, info types.EpochInfo) int64 {
	nominal := params.NominalEpochSeconds()
	if info.LastEpochTime <= 0 {
		return nominal
	}
	elapsed := ctx.BlockTime().Unix() - info.LastEpochTime
	if elapsed <= 0 {
		return nominal
	}
	if max := maxEpochPeriod(params); max > 0 && elapsed > max {
		return max
	}
	return elapsed
}

// targetAPYEmission is the target_apy mode's emission for the epoch now
// ending, clamped to the cap: what the bonded stake needs to earn
// target_apy_bps a year once the fee split has taken its share.
func (k Keeper) targetAPYEmission(ctx sdk.Context, params types.Params, info types.EpochInfo) math.Int {
	return k.targetAPYEmissionFor(ctx, params, info, epochSeconds(ctx, params, info))
}

// targetAPYEmissionFor is targetAPYEmission for an epoch of the given length.
func (k Keeper) targetAPYEmissionFor(ctx sdk.Context, params types.Params, info types.EpochInfo, seconds int64) math.Int {
	bonded := math.ZeroInt()
	if BondedTokens != nil {
		bonded = BondedTokens(ctx)
	}
	reach := math.LegacyZeroDec()
	if StakerReach != nil {
		reach = StakerReach(ctx)
	}
	amount := types.TargetAPYEmission(bonded, params.TargetAPYBps, reach, seconds)
	return params.ClampToCap(amount, info.TotalMinted)
}

// settleStakingBonus runs x/stakingtier's settlement against what the cap
// still allows after mintedSoFar, and returns what it minted. A failure is
// logged and settles nothing: the epoch's base emission stands, and the bonus
// period is settled at the next epoch instead of halting the chain.
func (k Keeper) settleStakingBonus(ctx sdk.Context, params types.Params, mintedSoFar, baseEmission math.Int) math.Int {
	remaining, capped := params.RemainingCap(mintedSoFar)
	cacheCtx, write := ctx.CacheContext()
	minted, err := SettleStakingBonus(cacheCtx, baseEmission, remaining, capped, maxEpochPeriod(params), k.mintStakingBonus)
	if err != nil {
		k.logger.Error("staking tier bonus not settled", "error", err, "height", ctx.BlockHeight())
		return math.ZeroInt()
	}
	if minted.IsNil() || minted.IsNegative() {
		minted = math.ZeroInt()
	}
	if capped && minted.GT(remaining) {
		// Never count more than the cap allowed; the settlement is refused
		// whole rather than trusted.
		k.logger.Error("staking tier bonus minted over the cap; discarded",
			"minted", minted.String(), "remaining", remaining.String())
		return math.ZeroInt()
	}
	write()
	return minted
}

// mintStakingBonus mints amount into this module and moves it to the
// stakingtier module account.
func (k Keeper) mintStakingBonus(ctx sdk.Context, amount math.Int) error {
	if !amount.IsPositive() {
		return nil
	}
	coins := sdk.NewCoins(sdk.NewCoin("uqor", amount))
	if err := k.bankKeeper.MintCoins(ctx, types.ModuleName, coins); err != nil {
		return fmt.Errorf("mint staking tier bonus: %w", err)
	}
	if err := k.bankKeeper.SendCoinsFromModuleToModule(ctx, types.ModuleName, stakingTierModule, coins); err != nil {
		return fmt.Errorf("send staking tier bonus: %w", err)
	}
	return nil
}

// --- Genesis ---

// InitGenesis initializes the module state from genesis.
func (k Keeper) InitGenesis(ctx sdk.Context, gs types.GenesisState) {
	if err := k.SetParams(ctx, gs.Params); err != nil {
		panic(fmt.Sprintf("failed to set inflation params: %v", err))
	}
	if err := k.setEpochInfo(ctx, gs.EpochInfo); err != nil {
		panic(fmt.Sprintf("failed to set inflation epoch info: %v", err))
	}
}

// ExportGenesis exports the module state to genesis.
func (k Keeper) ExportGenesis(ctx sdk.Context) *types.GenesisState {
	return &types.GenesisState{
		Params:    k.GetParams(ctx),
		EpochInfo: k.GetEpochInfo(ctx),
	}
}

// Authority returns the account allowed to update params (the gov module).
func (k Keeper) Authority() string { return k.authority }
