package keeper

import (
	"encoding/binary"
	"encoding/json"
	"fmt"

	"cosmossdk.io/log"
	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"

	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/gasabstraction/types"
)

// Keeper manages the gasabstraction module state.
type Keeper struct {
	cdc      codec.Codec
	storeKey storetypes.StoreKey
	logger   log.Logger

	// deps is shared by every copy of the keeper (the ante decorator's, the
	// module's), so dependencies set after construction reach all of them.
	deps *types.ConversionDeps
}

// ConversionEnabled answers, per block and from chain state, whether fee
// conversion (the float refill, config updates) is on. Wired by the
// application to the protocol-feature record; unset or false keeps the module
// as it was.
var ConversionEnabled func(ctx sdk.Context) bool

func conversionEnabled(ctx sdk.Context) bool {
	return ConversionEnabled != nil && ConversionEnabled(ctx)
}

// PoolTypePricingEnabled answers whether the gasabstraction-pool-type-pricing
// switch is on. The ante path reads the switch itself; here it
// only makes the ConversionRate query refuse what the ante path refuses.
var PoolTypePricingEnabled func(ctx sdk.Context) bool

func poolTypePricing(ctx sdk.Context) bool {
	return PoolTypePricingEnabled != nil && PoolTypePricingEnabled(ctx)
}

// UniqueDenomsEnabled answers whether FeatureGasAbstractionUniqueDenoms is
// on: a configuration listing a fee denom twice is refused when stored.
var UniqueDenomsEnabled func(ctx sdk.Context) bool

// NewKeeper creates a new gas abstraction keeper.
func NewKeeper(
	cdc codec.Codec,
	storeKey storetypes.StoreKey,
	logger log.Logger,
) Keeper {
	return Keeper{
		cdc:      cdc,
		storeKey: storeKey,
		logger:   logger.With("module", types.ModuleName),
		deps:     &types.ConversionDeps{},
	}
}

// SetConversionDeps sets what the float refill and the float query need.
func (k Keeper) SetConversionDeps(d types.ConversionDeps) { *k.deps = d }

// Deps returns the conversion dependencies.
func (k Keeper) Deps() types.ConversionDeps { return *k.deps }

// BlockConversionUsed is the native amount the float has paid out in the
// current block.
func (k Keeper) BlockConversionUsed(ctx sdk.Context) math.Int {
	bz := ctx.KVStore(k.storeKey).Get(types.BlockConversionUsedKey)
	if len(bz) < 8 || int64(binary.BigEndian.Uint64(bz[:8])) != ctx.BlockHeight() {
		return math.ZeroInt()
	}
	v, ok := math.NewIntFromString(string(bz[8:]))
	if !ok {
		return math.ZeroInt()
	}
	return v
}

// AddBlockConversionUsed adds amount to the current block's usage. One key,
// overwritten each block, so the record never grows.
func (k Keeper) AddBlockConversionUsed(ctx sdk.Context, amount math.Int) {
	total := k.BlockConversionUsed(ctx).Add(amount)
	bz := binary.BigEndian.AppendUint64(nil, uint64(ctx.BlockHeight()))
	ctx.KVStore(k.storeKey).Set(types.BlockConversionUsedKey, append(bz, []byte(total.String())...))
}

// Logger returns the module logger.
func (k Keeper) Logger() log.Logger { return k.logger }

// --- Config ---

// GetConfig returns the gas abstraction module configuration.
func (k Keeper) GetConfig(ctx sdk.Context) types.GasAbstractionConfig {
	store := ctx.KVStore(k.storeKey)
	bz := store.Get(types.ConfigKey)
	if bz == nil {
		return types.DefaultGasAbstractionConfig()
	}
	var config types.GasAbstractionConfig
	if err := json.Unmarshal(bz, &config); err != nil {
		k.logger.Error("failed to unmarshal gasabstraction config, using defaults", "error", err)
		return types.DefaultGasAbstractionConfig()
	}
	return config
}

// SetConfig validates and stores the gas abstraction module configuration.
// A rate that does not parse or is not positive is refused, so the fee
// conversion can never read one.
func (k Keeper) SetConfig(ctx sdk.Context, config types.GasAbstractionConfig) error {
	if err := config.Validate(); err != nil {
		return err
	}
	if UniqueDenomsEnabled != nil && UniqueDenomsEnabled(ctx) {
		if err := config.ValidateUniqueDenoms(); err != nil {
			return err
		}
	}
	store := ctx.KVStore(k.storeKey)
	bz, err := json.Marshal(config)
	if err != nil {
		return err
	}
	store.Set(types.ConfigKey, bz)
	return nil
}

// IsEnabled returns whether gas abstraction is enabled.
func (k Keeper) IsEnabled(ctx sdk.Context) bool {
	return k.GetConfig(ctx).Enabled
}

// GetAcceptedTokens returns the list of accepted fee tokens.
func (k Keeper) GetAcceptedTokens(ctx sdk.Context) []types.AcceptedFeeToken {
	return k.GetConfig(ctx).AcceptedTokens
}

// --- Genesis ---

// InitGenesis initializes the module state from genesis.
func (k Keeper) InitGenesis(ctx sdk.Context, gs types.GenesisState) {
	if err := k.SetConfig(ctx, gs.Config); err != nil {
		panic(fmt.Sprintf("failed to set gasabstraction config: %v", err))
	}
}

// ExportGenesis exports the module state to genesis.
func (k Keeper) ExportGenesis(ctx sdk.Context) *types.GenesisState {
	return &types.GenesisState{
		Config: k.GetConfig(ctx),
	}
}
