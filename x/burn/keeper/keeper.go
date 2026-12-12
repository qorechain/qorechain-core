package keeper

import (
	"context"
	"encoding/json"
	"fmt"

	"cosmossdk.io/log"
	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"

	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
	authtypes "github.com/cosmos/cosmos-sdk/x/auth/types"

	"github.com/qorechain/qorechain-core/x/burn/types"
)

// BankKeeper defines the expected bank keeper interface for the burn module.
type BankKeeper interface {
	BurnCoins(ctx context.Context, moduleName string, coins sdk.Coins) error
	SendCoinsFromModuleToModule(ctx context.Context, senderModule, recipientModule string, amt sdk.Coins) error
	SendCoinsFromModuleToAccount(ctx context.Context, senderModule string, recipient sdk.AccAddress, amt sdk.Coins) error
	GetBalance(ctx context.Context, addr sdk.AccAddress, denom string) sdk.Coin
}

// DistributionKeeper is what this module needs to tell the part of the
// distribution module's balance that backs a claim from the part that does
// not. Only reads.
type DistributionKeeper interface {
	// TotalOwed is everything the distribution module is liable for: rewards
	// credited to validators and their delegators, commission not yet
	// withdrawn, and whatever community pool it still holds.
	TotalOwed(ctx sdk.Context) math.Int
	// ClaimsOwed is the corrected liability: outstanding rewards (which
	// already contain the unwithdrawn commission) plus the community pool.
	// TotalOwed counts the commission twice and is kept only
	// so the v3.2.0 handler replays identically.
	ClaimsOwed(ctx sdk.Context) math.Int
}

// distributionModuleName is the module account the staker share was deposited
// into, and the one a release moves coins out of.
const distributionModuleName = "distribution"

// Keeper manages the burn module state.
type Keeper struct {
	cdc         codec.Codec
	storeKey    storetypes.StoreKey
	bankKeeper  BankKeeper
	distrKeeper DistributionKeeper
	// authority is the only account allowed to release the stranded share.
	authority string
	logger    log.Logger
}

// NewKeeper creates a new burn keeper.
func NewKeeper(
	cdc codec.Codec,
	storeKey storetypes.StoreKey,
	bankKeeper BankKeeper,
	distrKeeper DistributionKeeper,
	authority string,
	logger log.Logger,
) Keeper {
	return Keeper{
		cdc:         cdc,
		storeKey:    storeKey,
		bankKeeper:  bankKeeper,
		distrKeeper: distrKeeper,
		authority:   authority,
		logger:      logger.With("module", types.ModuleName),
	}
}

// Authority returns the account permitted to release the stranded share.
func (k Keeper) Authority() string { return k.authority }

// distributionModuleAddress is the account the stranded share sits in.
func (k Keeper) distributionModuleAddress() sdk.AccAddress {
	return authtypes.NewModuleAddress(distributionModuleName)
}

// Logger returns the module logger.
func (k Keeper) Logger() log.Logger { return k.logger }

// --- Params ---

// GetParams returns the burn module parameters.
func (k Keeper) GetParams(ctx sdk.Context) types.Params {
	store := ctx.KVStore(k.storeKey)
	bz := store.Get(types.ParamsKey)
	if bz == nil {
		return types.DefaultParams()
	}
	var params types.Params
	if err := json.Unmarshal(bz, &params); err != nil {
		k.logger.Warn("failed to unmarshal burn params, using defaults", "error", err)
		return types.DefaultParams()
	}
	return params
}

// SetParams stores the burn module parameters.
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

// --- Burn Stats ---

// GetBurnStats returns the aggregate burn statistics.
func (k Keeper) GetBurnStats(ctx sdk.Context) types.BurnStats {
	store := ctx.KVStore(k.storeKey)
	bz := store.Get(types.TotalBurnedKey)
	if bz == nil {
		return types.DefaultBurnStats()
	}
	var stats types.BurnStats
	if err := json.Unmarshal(bz, &stats); err != nil {
		k.logger.Warn("failed to unmarshal burn stats, using defaults", "error", err)
		return types.DefaultBurnStats()
	}
	return stats
}

func (k Keeper) setBurnStats(ctx sdk.Context, stats types.BurnStats) error {
	store := ctx.KVStore(k.storeKey)
	bz, err := json.Marshal(stats)
	if err != nil {
		return err
	}
	store.Set(types.TotalBurnedKey, bz)
	return nil
}

// GetTotalBurned returns the total amount of uqor burned.
func (k Keeper) GetTotalBurned(ctx sdk.Context) math.Int {
	return k.GetBurnStats(ctx).TotalBurned
}

// --- Burn Records ---

func (k Keeper) addBurnRecord(ctx sdk.Context, record types.BurnRecord) error {
	store := ctx.KVStore(k.storeKey)
	suffix := fmt.Sprintf("%020d/%s", record.Height, record.Source)
	if record.TxHash != "" {
		suffix += "/" + record.TxHash
	}
	sbz := []byte(suffix)
	key := make([]byte, 0, len(types.BurnRecordPrefix)+len(sbz))
	key = append(key, types.BurnRecordPrefix...)
	key = append(key, sbz...)
	bz, err := json.Marshal(record)
	if err != nil {
		return err
	}
	store.Set(key, bz)
	return nil
}

// GetBurnRecords returns the most recent burn records up to limit.
func (k Keeper) GetBurnRecords(ctx sdk.Context, limit int) []types.BurnRecord {
	store := ctx.KVStore(k.storeKey)
	iter := storetypes.KVStoreReversePrefixIterator(store, types.BurnRecordPrefix)
	defer iter.Close()

	records := make([]types.BurnRecord, 0)
	for ; iter.Valid() && len(records) < limit; iter.Next() {
		var record types.BurnRecord
		if err := json.Unmarshal(iter.Value(), &record); err != nil {
			continue
		}
		records = append(records, record)
	}
	return records
}

// --- Core Burn ---

// BurnFromSource burns coins and records the event.
func (k Keeper) BurnFromSource(ctx sdk.Context, source types.BurnSource, amount math.Int, txHash string) error {
	if !types.IsValidBurnSource(source) {
		return types.ErrInvalidBurnSource
	}
	if !amount.IsPositive() {
		return types.ErrInvalidBurnAmount
	}

	params := k.GetParams(ctx)
	if !params.Enabled {
		return types.ErrBurnDisabled
	}

	// Burn from module account
	coins := sdk.NewCoins(sdk.NewCoin("uqor", amount))
	if err := k.bankKeeper.BurnCoins(ctx, types.ModuleName, coins); err != nil {
		return fmt.Errorf("failed to burn coins: %w", err)
	}

	// Update stats
	stats := k.GetBurnStats(ctx)
	stats.TotalBurned = stats.TotalBurned.Add(amount)
	if stats.BurnsBySource == nil {
		stats.BurnsBySource = make(map[types.BurnSource]math.Int)
	}
	prev, ok := stats.BurnsBySource[source]
	if !ok {
		prev = math.ZeroInt()
	}
	stats.BurnsBySource[source] = prev.Add(amount)
	stats.LastBurnHeight = ctx.BlockHeight()
	if err := k.setBurnStats(ctx, stats); err != nil {
		return err
	}

	// Record
	record := types.BurnRecord{
		Source: source,
		Amount: amount,
		Height: ctx.BlockHeight(),
		TxHash: txHash,
	}
	if err := k.addBurnRecord(ctx, record); err != nil {
		return err
	}
	// From burn-record-pruning, records past the retention window go, a
	// bounded number per burn.
	if recordPruningOn(ctx) {
		k.pruneBurnRecords(ctx)
	}

	k.logger.Info("burned coins",
		"source", source,
		"amount", amount.String(),
		"height", ctx.BlockHeight(),
	)

	// Emit event
	ctx.EventManager().EmitEvent(
		sdk.NewEvent(
			"burn",
			sdk.NewAttribute("source", string(source)),
			sdk.NewAttribute("amount", amount.String()),
		),
	)

	return nil
}

// --- Fee Distribution (EndBlocker) ---

// DistributeFees splits the fee collector balance according to params.
// Called in EndBlocker each block.
// StakerShareToStakersEnabled answers, per block and from chain state, whether
// the staker share stays in the fee collector (paid out by distribution) or
// is deposited in the distribution module's balance as it historically was.
// Wired by the application to the protocol-feature record.
var StakerShareToStakersEnabled func(ctx sdk.Context) bool

func (k Keeper) DistributeFees(ctx sdk.Context) error {
	// The AMM protocol fees routed into the fee collector since the last split
	// are consumed here whatever happens below, so a block whose split does
	// not run cannot pass its AMM attribution on to later gas fees. Nothing
	// writes the record below the v3.2.2 plan height (amm-protocol-fee), so
	// there this reads an absent key and changes nothing.
	ammPending := k.takeAMMPendingProtocolFee(ctx)

	params := k.GetParams(ctx)

	// The failed_tx channel (v3.2.2). The block's accumulator is emptied every
	// block it is on, whatever happens below, so fees never carry over into the
	// next block's figure.
	failedChannel := failedTxBurnOn(ctx)
	failedFees := math.ZeroInt()
	if failedChannel {
		failedFees = k.consumeFailedTxFees(ctx)
	}

	if !params.Enabled {
		return nil
	}

	// Get fee collector balance
	feeCollectorAddr := authtypes.NewModuleAddress("fee_collector")
	balance := k.bankKeeper.GetBalance(ctx, feeCollectorAddr, "uqor")
	if balance.IsZero() {
		return nil
	}

	totalFees := balance.Amount

	var burnAmount, treasuryAmount, stakerAmount, lightNodeAmount math.Int
	if failedChannel {
		// failed_tx_burn_rate of the failed transactions' fees is burned first,
		// as its own channel; the rest of the balance is split as usual. The
		// shares are read from params here; they equal the historical constants
		// on both networks, so the split itself does not change.
		totalFees = totalFees.Sub(k.burnFailedTxShare(ctx, params, failedFees, totalFees))
		burnAmount = shareOf(totalFees, params.GasBurnRate)
		treasuryAmount = shareOf(totalFees, params.TreasuryShare)
		stakerAmount = shareOf(totalFees, params.StakerShare)
		lightNodeAmount = shareOf(totalFees, params.LightNodeShare)
	} else {
		// SECURITY: Compute all shares explicitly with remainder going to validators
		burnAmount = totalFees.MulRaw(30).QuoRaw(100)
		treasuryAmount = totalFees.MulRaw(20).QuoRaw(100)
		stakerAmount = totalFees.MulRaw(10).QuoRaw(100)
		lightNodeAmount = totalFees.MulRaw(3).QuoRaw(100)
	}
	validatorAmount := totalFees.Sub(burnAmount).Sub(treasuryAmount).Sub(stakerAmount).Sub(lightNodeAmount)

	// The part of the burn that came from AMM protocol fees is recorded under
	// BurnSourceAMM. The coins still move once, with the block's other fees,
	// in the same shares; only the attribution of the burned part changes.
	ammBurn := math.ZeroInt()
	if ammPending.IsPositive() {
		if ammPending.GT(totalFees) {
			ammBurn = burnAmount
		} else {
			ammBurn = ammPending.MulRaw(30).QuoRaw(100)
			if ammBurn.GT(burnAmount) {
				ammBurn = burnAmount
			}
		}
	}
	gasBurn := burnAmount.Sub(ammBurn)

	// Send burn portion to burn module, then burn it
	if burnAmount.IsPositive() {
		burnCoins := sdk.NewCoins(sdk.NewCoin("uqor", burnAmount))
		if err := k.bankKeeper.SendCoinsFromModuleToModule(ctx, "fee_collector", types.ModuleName, burnCoins); err != nil {
			k.logger.Warn("failed to send fees to burn module", "error", err)
		} else {
			if ammBurn.IsPositive() {
				if err := k.BurnFromSource(ctx, types.BurnSourceAMM, ammBurn, ""); err != nil {
					k.logger.Warn("failed to burn amm protocol fees", "error", err)
				}
			}
			if gasBurn.IsPositive() {
				if err := k.BurnFromSource(ctx, types.BurnSourceGasFee, gasBurn, ""); err != nil {
					k.logger.Warn("failed to burn gas fees", "error", err)
				}
			}
		}
	}

	// Send treasury portion to protocol pool
	if treasuryAmount.IsPositive() {
		treasuryCoins := sdk.NewCoins(sdk.NewCoin("uqor", treasuryAmount))
		if err := k.bankKeeper.SendCoinsFromModuleToModule(ctx, "fee_collector", "protocolpool", treasuryCoins); err != nil {
			k.logger.Warn("failed to send fees to treasury", "error", err)
		}
	}

	// Below the release upgrade height the staker share goes where it always
	// went, into the distribution module's balance, so history replays
	// byte-identically; the switch below is a protocol feature the upgrade
	// handler turns on at the plan height, everywhere at once.
	// This branch is only the destination of the staker share; everything
	// after it (the light-node share, the bookkeeping) runs in both cases.
	if !(StakerShareToStakersEnabled != nil && StakerShareToStakersEnabled(ctx)) && stakerAmount.IsPositive() {
		stakerCoins := sdk.NewCoins(sdk.NewCoin("uqor", stakerAmount))
		if err := k.bankKeeper.SendCoinsFromModuleToModule(ctx, "fee_collector", "distribution", stakerCoins); err != nil {
			k.logger.Warn("failed to send fees to staker distribution", "error", err)
		}
	}

	// THE STAKER SHARE STAYS IN fee_collector. It is not moved anywhere.
	//
	// It used to be sent to the distribution module account with a plain
	// module-to-module transfer. That puts coins in the module's balance without
	// touching ValidatorOutstandingRewards, which is the ledger claims are paid
	// from, so nobody could ever claim them: every emission added to a balance the
	// distribution module did not know it held. Measured at about 10.47 million QOR
	// stranded before this change. The distribution module allocates whatever it
	// finds in fee_collector at the start of each block to validators and their
	// delegators, so leaving the share there is what makes it a staking reward
	// rather than a deposit. The coins already stranded are a separate, one-off
	// migration and a decision about where they go; this only stops the pile from
	// growing.

	// Send light node portion to lightnode module account
	if lightNodeAmount.IsPositive() {
		lightNodeCoins := sdk.NewCoins(sdk.NewCoin("uqor", lightNodeAmount))
		if err := k.bankKeeper.SendCoinsFromModuleToModule(ctx, "fee_collector", "lightnode", lightNodeCoins); err != nil {
			k.logger.Warn("failed to send fees to lightnode module", "error", err)
		}
	}

	// The validator share and the staker share both stay in fee_collector, 47%
	// together, and the distribution module splits that between validators and
	// delegators by stake and commission. The two names describe the same flow
	// from the chain's point of view; the split between them is set by each
	// validator's commission rate, not by this module.
	_ = validatorAmount
	_ = stakerAmount

	return nil
}

// --- AMM protocol fee attribution ---

// RecordAMMProtocolFee notes that `amount` uqor now in the fee collector is an
// AMM protocol fee (v3.2.2, amm-protocol-fee). The AMM calls it right after
// moving the coins; this block's DistributeFees consumes the record.
func (k Keeper) RecordAMMProtocolFee(ctx sdk.Context, amount math.Int) error {
	if amount.IsNil() || !amount.IsPositive() {
		return nil
	}
	next := k.GetAMMPendingProtocolFee(ctx).Add(amount)
	bz, err := next.Marshal()
	if err != nil {
		return err
	}
	ctx.KVStore(k.storeKey).Set(types.AMMPendingProtocolFeeKey, bz)
	return nil
}

// GetAMMPendingProtocolFee is the AMM protocol fee recorded since the last split.
func (k Keeper) GetAMMPendingProtocolFee(ctx sdk.Context) math.Int {
	bz := ctx.KVStore(k.storeKey).Get(types.AMMPendingProtocolFeeKey)
	if len(bz) == 0 {
		return math.ZeroInt()
	}
	var v math.Int
	if err := v.Unmarshal(bz); err != nil {
		return math.ZeroInt()
	}
	return v
}

// takeAMMPendingProtocolFee reads and clears the record. It deletes only a key
// that exists, so a block with no AMM protocol fee writes nothing.
func (k Keeper) takeAMMPendingProtocolFee(ctx sdk.Context) math.Int {
	store := ctx.KVStore(k.storeKey)
	bz := store.Get(types.AMMPendingProtocolFeeKey)
	if len(bz) == 0 {
		return math.ZeroInt()
	}
	store.Delete(types.AMMPendingProtocolFeeKey)
	var v math.Int
	if err := v.Unmarshal(bz); err != nil || v.IsNegative() {
		return math.ZeroInt()
	}
	return v
}

// --- Block TX Counter ---

// IncrementBlockTxCount increments the per-block transaction counter.
// Called from the ante handler for each transaction processed.
func (k Keeper) IncrementBlockTxCount(ctx sdk.Context) {
	store := ctx.KVStore(k.storeKey)
	bz := store.Get(types.BlockTxCountKey)
	var count uint64
	if bz != nil {
		count = sdk.BigEndianToUint64(bz)
	}
	count++
	store.Set(types.BlockTxCountKey, sdk.Uint64ToBigEndian(count))
}

// ConsumeBlockTxCount reads and resets the per-block TX counter.
func (k Keeper) ConsumeBlockTxCount(ctx sdk.Context) uint64 {
	store := ctx.KVStore(k.storeKey)
	bz := store.Get(types.BlockTxCountKey)
	if bz == nil {
		return 0
	}
	count := sdk.BigEndianToUint64(bz)
	store.Delete(types.BlockTxCountKey)
	return count
}

// --- Milestone Burn ---

// GetMilestoneState returns the current milestone tracking state.
func (k Keeper) GetMilestoneState(ctx sdk.Context) types.MilestoneState {
	store := ctx.KVStore(k.storeKey)
	bz := store.Get(types.MilestoneStateKey)
	if bz == nil {
		return types.DefaultMilestoneState()
	}
	var state types.MilestoneState
	if err := json.Unmarshal(bz, &state); err != nil {
		return types.DefaultMilestoneState()
	}
	return state
}

func (k Keeper) setMilestoneState(ctx sdk.Context, state types.MilestoneState) error {
	store := ctx.KVStore(k.storeKey)
	bz, err := json.Marshal(state)
	if err != nil {
		return err
	}
	store.Set(types.MilestoneStateKey, bz)
	return nil
}

// CheckMilestoneBurn increments the cumulative TX count and triggers milestone
// burns when thresholds are crossed. Called from EndBlocker with the block's TX count.
func (k Keeper) CheckMilestoneBurn(ctx sdk.Context, blockTxCount uint64) error {
	if blockTxCount == 0 {
		return nil
	}

	params := k.GetParams(ctx)
	if !params.Enabled || len(params.MilestoneBurnSchedule) == 0 {
		return nil
	}

	state := k.GetMilestoneState(ctx)
	prevCount := state.CumulativeTxCount
	state.CumulativeTxCount += blockTxCount

	if MilestoneRetryEnabled != nil && MilestoneRetryEnabled(ctx) {
		k.triggerMilestones(ctx, params, &state)
		return k.setMilestoneState(ctx, state)
	}

	// Check each tier above the last triggered index
	for i := state.LastTriggeredIndex + 1; i < len(params.MilestoneBurnSchedule); i++ {
		tier := params.MilestoneBurnSchedule[i]
		if state.CumulativeTxCount >= tier.TxThreshold && prevCount < tier.TxThreshold {
			// Milestone crossed — burn from treasury (protocol pool)
			burnCoins := sdk.NewCoins(sdk.NewCoin("uqor", tier.BurnAmount))
			if err := k.bankKeeper.SendCoinsFromModuleToModule(ctx, "protocolpool", types.ModuleName, burnCoins); err != nil {
				k.logger.Warn("milestone burn: failed to move funds from treasury",
					"tier", i, "threshold", tier.TxThreshold, "error", err)
				continue
			}
			if err := k.BurnFromSource(ctx, types.BurnSourceMilestone, tier.BurnAmount, ""); err != nil {
				k.logger.Warn("milestone burn: failed to burn",
					"tier", i, "threshold", tier.TxThreshold, "error", err)
				continue
			}
			state.LastTriggeredIndex = i

			k.logger.Info("milestone burn triggered",
				"threshold", tier.TxThreshold,
				"burn_amount", tier.BurnAmount.String(),
				"cumulative_tx", state.CumulativeTxCount,
			)

			ctx.EventManager().EmitEvent(
				sdk.NewEvent(
					"milestone_burn",
					sdk.NewAttribute("tx_threshold", fmt.Sprintf("%d", tier.TxThreshold)),
					sdk.NewAttribute("burn_amount", tier.BurnAmount.String()),
					sdk.NewAttribute("cumulative_tx_count", fmt.Sprintf("%d", state.CumulativeTxCount)),
				),
			)
		}
	}

	return k.setMilestoneState(ctx, state)
}

// MilestoneRetryEnabled answers, per block and from chain state, whether a
// milestone tier whose burn failed is retried rather than skipped forever.
// Wired by the application to the EVM ante parity switch, the release that
// makes every transaction count toward the milestones.
var MilestoneRetryEnabled func(ctx sdk.Context) bool

// triggerMilestones burns every tier, in order, whose threshold the count has
// reached and that has not been burned yet. The historical loop fired a tier
// only in the block that crossed it: if moving the funds failed that block, the
// tier was never tried again, and the tiers after it could still fire. Here a
// failed tier stops the loop and is retried with the next block that has
// transactions, so tiers burn exactly once and in order.
func (k Keeper) triggerMilestones(ctx sdk.Context, params types.Params, state *types.MilestoneState) {
	for i := state.LastTriggeredIndex + 1; i < len(params.MilestoneBurnSchedule); i++ {
		tier := params.MilestoneBurnSchedule[i]
		if state.CumulativeTxCount < tier.TxThreshold {
			return
		}
		cctx, write := ctx.CacheContext()
		burnCoins := sdk.NewCoins(sdk.NewCoin("uqor", tier.BurnAmount))
		if err := k.bankKeeper.SendCoinsFromModuleToModule(cctx, "protocolpool", types.ModuleName, burnCoins); err != nil {
			k.logger.Warn("milestone burn: failed to move funds from treasury; will retry",
				"tier", i, "threshold", tier.TxThreshold, "error", err)
			return
		}
		if err := k.BurnFromSource(cctx, types.BurnSourceMilestone, tier.BurnAmount, ""); err != nil {
			k.logger.Warn("milestone burn: failed to burn; will retry",
				"tier", i, "threshold", tier.TxThreshold, "error", err)
			return
		}
		write()
		state.LastTriggeredIndex = i
		k.logger.Info("milestone burn triggered",
			"threshold", tier.TxThreshold,
			"burn_amount", tier.BurnAmount.String(),
			"cumulative_tx", state.CumulativeTxCount,
		)
		ctx.EventManager().EmitEvent(
			sdk.NewEvent(
				"milestone_burn",
				sdk.NewAttribute("tx_threshold", fmt.Sprintf("%d", tier.TxThreshold)),
				sdk.NewAttribute("burn_amount", tier.BurnAmount.String()),
				sdk.NewAttribute("cumulative_tx_count", fmt.Sprintf("%d", state.CumulativeTxCount)),
			),
		)
	}
}

// --- Genesis ---

// InitGenesis initializes the module state from genesis.
func (k Keeper) InitGenesis(ctx sdk.Context, gs types.GenesisState) {
	if err := k.SetParams(ctx, gs.Params); err != nil {
		panic(fmt.Sprintf("failed to set burn params: %v", err))
	}
	if err := k.setBurnStats(ctx, gs.Stats); err != nil {
		panic(fmt.Sprintf("failed to set burn stats: %v", err))
	}
	for _, r := range gs.Records {
		if err := k.addBurnRecord(ctx, r); err != nil {
			panic(fmt.Sprintf("failed to add burn record: %v", err))
		}
	}
	if err := k.setMilestoneState(ctx, gs.MilestoneState); err != nil {
		panic(fmt.Sprintf("failed to set milestone state: %v", err))
	}
	// The stranded share record survives export and import, so
	// a chain relaunched from an export can still release it by vote.
	if gs.StrandedRewards != nil {
		if err := k.SetStrandedRewards(ctx, *gs.StrandedRewards); err != nil {
			panic(fmt.Sprintf("failed to set stranded rewards: %v", err))
		}
	}
}

// ExportGenesis exports the module state to genesis.
func (k Keeper) ExportGenesis(ctx sdk.Context) *types.GenesisState {
	// The AMM protocol-fee record lives only between a swap and the same
	// block's fee split, so a committed state never holds one. If it did, the
	// export would silently lose an attribution; refuse instead.
	if pending := k.GetAMMPendingProtocolFee(ctx); !pending.IsZero() {
		panic(fmt.Sprintf("burn export: amm protocol-fee record not consumed: %s", pending))
	}
	gs := &types.GenesisState{
		Params:         k.GetParams(ctx),
		Stats:          k.GetBurnStats(ctx),
		Records:        k.GetBurnRecords(ctx, types.MaxExportRecords),
		MilestoneState: k.GetMilestoneState(ctx),
	}
	if rec := k.GetStrandedRewards(ctx); rec.Initialized {
		gs.StrandedRewards = &rec
	}
	return gs
}
