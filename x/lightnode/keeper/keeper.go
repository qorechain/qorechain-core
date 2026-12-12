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
	govtypes "github.com/cosmos/cosmos-sdk/x/gov/types"

	licensetypes "github.com/qorechain/qorechain-core/x/license/types"
	"github.com/qorechain/qorechain-core/x/lightnode/types"
)

// BankKeeper defines the expected bank keeper interface for the lightnode module.
type BankKeeper interface {
	SendCoinsFromModuleToModule(ctx context.Context, senderModule, recipientModule string, amt sdk.Coins) error
	SendCoinsFromModuleToAccount(ctx context.Context, senderModule string, recipientAddr sdk.AccAddress, amt sdk.Coins) error
	SendCoinsFromAccountToModule(ctx context.Context, senderAddr sdk.AccAddress, recipientModule string, amt sdk.Coins) error
	GetBalance(ctx context.Context, addr sdk.AccAddress, denom string) sdk.Coin
}

// StakingKeeper defines the staking surface the lightnode module needs to read
// an operator's ACTUAL bonded (delegated) stake — replacing self-reported values.
// *stakingkeeper.Keeper satisfies this.
type StakingKeeper interface {
	GetDelegatorBonded(ctx context.Context, delegator sdk.AccAddress) (math.Int, error)
}

// LicenseKeeper defines the license surface the lightnode module needs to gate
// registration behind an authority-granted operator license. The license module
// keeper (a wider interface) satisfies this.
type LicenseKeeper interface {
	HasActiveLicense(ctx sdk.Context, grantee, featureID string) bool
}

// Keeper manages the lightnode module state.
type Keeper struct {
	cdc           codec.Codec
	storeKey      storetypes.StoreKey
	bankKeeper    BankKeeper
	stakingKeeper StakingKeeper
	licenseKeeper LicenseKeeper
	logger        log.Logger

	// authority is the only account allowed to move the reserved reward pool.
	// It is the gov module account, so the pool moves by vote and not by
	// whoever registers a light node first.
	authority string
}

// NewKeeper creates a new lightnode keeper.
func NewKeeper(
	cdc codec.Codec,
	storeKey storetypes.StoreKey,
	bankKeeper BankKeeper,
	stakingKeeper StakingKeeper,
	licenseKeeper LicenseKeeper,
	logger log.Logger,
) Keeper {
	return Keeper{
		cdc:           cdc,
		storeKey:      storeKey,
		bankKeeper:    bankKeeper,
		stakingKeeper: stakingKeeper,
		licenseKeeper: licenseKeeper,
		logger:        logger.With("module", types.ModuleName),
		authority:     authtypes.NewModuleAddress(govtypes.ModuleName).String(),
	}
}

// Authority returns the account permitted to move the reserved reward pool.
func (k Keeper) Authority() string { return k.authority }

// HasOperatorLicense reports whether an operator holds an active light-node
// operator license (granted by the governance authority after the dashboard fee).
func (k Keeper) HasOperatorLicense(ctx sdk.Context, address string) bool {
	if k.licenseKeeper == nil {
		return false
	}
	return k.licenseKeeper.HasActiveLicense(ctx, address, licensetypes.FeatureLightNodeOperator)
}

// Logger returns the module logger.
func (k Keeper) Logger() log.Logger { return k.logger }

// GetOperatorStake returns an operator's REAL bonded (delegated) stake in uqor,
// queried from the staking keeper. Returns zero on any error or if staking is
// unavailable (defensive — never panics during EndBlocker reward distribution).
func (k Keeper) GetOperatorStake(ctx sdk.Context, address string) math.Int {
	if k.stakingKeeper == nil {
		return math.ZeroInt()
	}
	addr, err := sdk.AccAddressFromBech32(address)
	if err != nil {
		return math.ZeroInt()
	}
	bonded, err := k.stakingKeeper.GetDelegatorBonded(ctx, addr)
	if err != nil {
		k.logger.Warn("lightnode: failed to read delegator bonded stake",
			"operator", address, "err", err)
		return math.ZeroInt()
	}
	return bonded
}

// --- Params ---

// GetParams returns the lightnode module parameters.
func (k Keeper) GetParams(ctx sdk.Context) types.Params {
	store := ctx.KVStore(k.storeKey)
	bz := store.Get(types.ParamsKey)
	if bz == nil {
		return types.DefaultParams()
	}
	var params types.Params
	if err := json.Unmarshal(bz, &params); err != nil {
		k.logger.Warn("failed to unmarshal lightnode params, using defaults", "error", err)
		return types.DefaultParams()
	}
	// Params written before a field existed decode with it unset, and stay
	// that way: the reward maths reads the bound through MaxRewardPerBlock(),
	// which supplies the default without materialising the field, so a later
	// SetParams writes the record back in the shape the history holds.
	return params
}

// SetParams stores the lightnode module parameters.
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

// --- Stats ---

// GetStats returns the aggregate light node statistics.
func (k Keeper) GetStats(ctx sdk.Context) types.LightNodeStats {
	store := ctx.KVStore(k.storeKey)
	bz := store.Get(types.StatsKey)
	if bz == nil {
		return types.DefaultLightNodeStats()
	}
	var stats types.LightNodeStats
	if err := json.Unmarshal(bz, &stats); err != nil {
		k.logger.Warn("failed to unmarshal lightnode stats, using defaults", "error", err)
		return types.DefaultLightNodeStats()
	}
	return stats
}

// SetStats stores the aggregate light node statistics.
func (k Keeper) SetStats(ctx sdk.Context, stats types.LightNodeStats) error {
	store := ctx.KVStore(k.storeKey)
	bz, err := json.Marshal(stats)
	if err != nil {
		return err
	}
	store.Set(types.StatsKey, bz)
	return nil
}

// --- Registration ---

// RegisterLightNode registers a new light node in the store.
func (k Keeper) RegisterLightNode(ctx sdk.Context, info types.LightNodeInfo) error {
	// Check max nodes
	stats := k.GetStats(ctx)
	params := k.GetParams(ctx)
	if stats.TotalRegistered >= params.MaxLightNodes {
		return types.ErrMaxNodesReached
	}

	// GATE 1: operator must hold an active light-node license, granted by the
	// governance authority after the off-chain (dashboard) registration fee.
	if !k.HasOperatorLicense(ctx, info.Address) {
		return types.ErrNoOperatorLicense
	}

	// GATE 2: operator must have at least MinDelegatedStake actually bonded
	// (read live from the staking keeper, not self-reported).
	if stake := k.GetOperatorStake(ctx, info.Address); stake.LT(params.MinDelegatedStake) {
		return types.ErrInsufficientStake.Wrapf("have %s uqor staked, need %s", stake, params.MinDelegatedStake)
	}

	// Check if already registered
	addr, err := sdk.AccAddressFromBech32(info.Address)
	if err != nil {
		return fmt.Errorf("invalid address: %w", err)
	}
	key := types.LightNodeKey(addr)
	store := ctx.KVStore(k.storeKey)
	if store.Has(key) {
		return types.ErrAlreadyRegistered
	}

	// SECURITY: Collect registration fee to prevent Sybil attacks
	if k.bankKeeper != nil {
		regFee := sdk.NewCoins(sdk.NewCoin("uqor", params.RegistrationFee))
		if err := k.bankKeeper.SendCoinsFromAccountToModule(ctx, addr, types.ModuleName, regFee); err != nil {
			return fmt.Errorf("failed to collect registration fee: %w", err)
		}
	}

	// SECURITY: Set registration height from context, not from user-supplied input
	info.RegisteredAt = ctx.BlockHeight()
	if RegistrationWindowEnabled != nil && RegistrationWindowEnabled(ctx) {
		info.RegisteredAtTime = ctx.BlockTime().Unix()
	}

	// Snapshot the heartbeat interval at registration time. Informational only:
	// surfaced in the query view so an operator can see the cadence they onboarded
	// under. The uptime maths does NOT read it (see ExpectedAccruedThrough).
	info.InitialHeartbeatInterval = params.HeartbeatInterval

	// Start the expectation cursor at registration: the node owes no heartbeats
	// for blocks before it existed.
	info.ExpectedAccruedThrough = info.RegisteredAt

	// Store node info
	bz, err := json.Marshal(info)
	if err != nil {
		return err
	}
	store.Set(key, bz)

	// Update stats
	stats.TotalRegistered++
	if info.Status == types.NodeStatusActive {
		stats.TotalActive++
	}
	if err := k.SetStats(ctx, stats); err != nil {
		return err
	}

	// Emit event
	ctx.EventManager().EmitEvent(
		sdk.NewEvent(
			types.EventTypeLightNodeRegister,
			sdk.NewAttribute(types.AttributeKeyAddress, info.Address),
			sdk.NewAttribute(types.AttributeKeyNodeType, string(info.NodeType)),
			sdk.NewAttribute(types.AttributeKeyVersion, info.Version),
			sdk.NewAttribute(types.AttributeKeyStatus, string(info.Status)),
		),
	)

	k.logger.Info("light node registered",
		"address", info.Address,
		"node_type", info.NodeType,
	)

	return nil
}

// DeregisterLightNode removes a light node from the registry.
func (k Keeper) DeregisterLightNode(ctx sdk.Context, address string) error {
	addr, err := sdk.AccAddressFromBech32(address)
	if err != nil {
		return fmt.Errorf("invalid address: %w", err)
	}
	key := types.LightNodeKey(addr)
	store := ctx.KVStore(k.storeKey)

	bz := store.Get(key)
	if bz == nil {
		return types.ErrNotRegistered
	}

	var info types.LightNodeInfo
	if err := json.Unmarshal(bz, &info); err != nil {
		return err
	}

	// Pay out anything still credited before the record goes away. The coins are
	// already sitting in the module account earmarked for this operator; dropping
	// the record without settling would leave the module holding a liability with
	// no claimant and permanently shrink what later nodes can be paid.
	if credited, ok := math.NewIntFromString(info.AccumulatedRewards); ok && credited.IsPositive() {
		coins := sdk.NewCoins(sdk.NewCoin("uqor", credited))
		if k.bankKeeper != nil {
			if err := k.bankKeeper.SendCoinsFromModuleToAccount(ctx, types.ModuleName, addr, coins); err != nil {
				return fmt.Errorf("failed to pay out rewards on deregistration: %w", err)
			}
		}
		k.addOutstanding(ctx, credited.Neg())

		ctx.EventManager().EmitEvent(
			sdk.NewEvent(
				types.EventTypeLightNodeClaimRewards,
				sdk.NewAttribute(types.AttributeKeyAddress, address),
				sdk.NewAttribute(types.AttributeKeyRewardAmount, credited.String()),
			),
		)
	}

	store.Delete(key)

	// Update stats
	stats := k.GetStats(ctx)
	if stats.TotalRegistered > 0 {
		stats.TotalRegistered--
	}
	if info.Status == types.NodeStatusActive && stats.TotalActive > 0 {
		stats.TotalActive--
	}
	if err := k.SetStats(ctx, stats); err != nil {
		return err
	}

	// Emit event
	ctx.EventManager().EmitEvent(
		sdk.NewEvent(
			types.EventTypeLightNodeDeregister,
			sdk.NewAttribute(types.AttributeKeyAddress, address),
		),
	)

	k.logger.Info("light node deregistered", "address", address)

	return nil
}

// GetLightNode retrieves a light node by address.
func (k Keeper) GetLightNode(ctx sdk.Context, address string) (types.LightNodeInfo, bool) {
	addr, err := sdk.AccAddressFromBech32(address)
	if err != nil {
		return types.LightNodeInfo{}, false
	}
	key := types.LightNodeKey(addr)
	store := ctx.KVStore(k.storeKey)

	bz := store.Get(key)
	if bz == nil {
		return types.LightNodeInfo{}, false
	}

	var info types.LightNodeInfo
	if err := json.Unmarshal(bz, &info); err != nil {
		return types.LightNodeInfo{}, false
	}
	return info, true
}

// GetAllLightNodes returns all registered light nodes.
func (k Keeper) GetAllLightNodes(ctx sdk.Context) []types.LightNodeInfo {
	store := ctx.KVStore(k.storeKey)
	iter := storetypes.KVStorePrefixIterator(store, types.LightNodePrefix)
	defer iter.Close()

	nodes := make([]types.LightNodeInfo, 0)
	for ; iter.Valid(); iter.Next() {
		var info types.LightNodeInfo
		if err := json.Unmarshal(iter.Value(), &info); err != nil {
			continue
		}
		nodes = append(nodes, info)
	}
	return nodes
}

// GetLightNodesByStatus returns light nodes filtered by status.
func (k Keeper) GetLightNodesByStatus(ctx sdk.Context, status string) []types.LightNodeInfo {
	all := k.GetAllLightNodes(ctx)
	filtered := make([]types.LightNodeInfo, 0)
	for _, node := range all {
		if string(node.Status) == status {
			filtered = append(filtered, node)
		}
	}
	return filtered
}

// GetLightNodeCount returns the total number of registered light nodes.
func (k Keeper) GetLightNodeCount(ctx sdk.Context) uint64 {
	return k.GetStats(ctx).TotalRegistered
}

// --- Heartbeat ---

// RecordHeartbeat records a liveness heartbeat for a light node.
func (k Keeper) RecordHeartbeat(ctx sdk.Context, address string, height int64) error {
	addr, err := sdk.AccAddressFromBech32(address)
	if err != nil {
		return fmt.Errorf("invalid address: %w", err)
	}
	key := types.LightNodeKey(addr)
	store := ctx.KVStore(k.storeKey)

	bz := store.Get(key)
	if bz == nil {
		return types.ErrNotRegistered
	}

	var info types.LightNodeInfo
	if err := json.Unmarshal(bz, &info); err != nil {
		return err
	}

	// Check heartbeat interval
	params := k.GetParams(ctx)
	if info.LastHeartbeat > 0 && (height-info.LastHeartbeat) < params.HeartbeatInterval {
		return types.ErrHeartbeatTooEarly
	}

	// Update heartbeat data
	info.LastHeartbeat = height
	info.TotalHeartbeats++

	// Accrue expected heartbeats forward from the last accounted height, at the
	// interval in force right now. Expectation is NEVER recomputed from the whole
	// history: doing so would re-rate every block a node has ever lived through at
	// whatever cadence governance last voted, halving every honest operator's
	// uptime when the interval drops (and gifting uptime to absent nodes when it
	// rises). Accruing forward means a param change only affects blocks after it.
	//
	// The cursor advances by whole intervals only, carrying the sub-interval
	// remainder into the next beat. That keeps accrual exact (with a constant
	// interval the running total is identical to the old
	// floor((height-registered)/interval)) and stops a node from erasing part of
	// what it owes by beating off-cadence.
	if params.HeartbeatInterval > 0 {
		accruedThrough := info.ExpectedAccruedThrough
		if accruedThrough <= 0 {
			// Record predates the cursor field, or came from a genesis file that
			// omits it. Reconstruct the mark the old whole-history formula had
			// effectively reached (registration plus the whole intervals it had
			// already charged), so the migration neither double-counts the span
			// already accounted nor forgives it.
			accruedThrough = info.RegisteredAt + int64(info.ExpectedHeartbeats)*params.HeartbeatInterval
		}
		if elapsed := height - accruedThrough; elapsed > 0 {
			accrued := elapsed / params.HeartbeatInterval
			info.ExpectedHeartbeats += uint64(accrued)
			info.ExpectedAccruedThrough = accruedThrough + accrued*params.HeartbeatInterval
		}
	}

	// If node was inactive, re-activate it
	prevStatus := info.Status
	info.Status = types.NodeStatusActive

	updated, err := json.Marshal(info)
	if err != nil {
		return err
	}
	store.Set(key, updated)

	// Update active count if status changed
	if prevStatus != types.NodeStatusActive {
		stats := k.GetStats(ctx)
		stats.TotalActive++
		if err := k.SetStats(ctx, stats); err != nil {
			return err
		}

		ctx.EventManager().EmitEvent(
			sdk.NewEvent(
				types.EventTypeLightNodeStatusChange,
				sdk.NewAttribute(types.AttributeKeyAddress, address),
				sdk.NewAttribute(types.AttributeKeyStatus, string(types.NodeStatusActive)),
			),
		)
	}

	// Emit heartbeat event
	ctx.EventManager().EmitEvent(
		sdk.NewEvent(
			types.EventTypeLightNodeHeartbeat,
			sdk.NewAttribute(types.AttributeKeyAddress, address),
			sdk.NewAttribute(types.AttributeKeyBlockHeight, fmt.Sprintf("%d", height)),
		),
	)

	return nil
}

// setLightNode stores a light node info in the KV store.
func (k Keeper) setLightNode(ctx sdk.Context, info types.LightNodeInfo) error {
	addr, err := sdk.AccAddressFromBech32(info.Address)
	if err != nil {
		return fmt.Errorf("invalid address: %w", err)
	}
	key := types.LightNodeKey(addr)
	store := ctx.KVStore(k.storeKey)
	bz, err := json.Marshal(info)
	if err != nil {
		return err
	}
	store.Set(key, bz)
	return nil
}

// moduleAddress returns the module account address for lightnode.
func moduleAddress() sdk.AccAddress {
	return authtypes.NewModuleAddress(types.ModuleName)
}
