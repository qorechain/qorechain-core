package keeper

import (
	"context"
	"fmt"

	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/govauth"
	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// GetEVMLimits returns the EVM execution limits governance set (zero fields,
// or none stored, mean the defaults). Off the gas meter: the limits are read
// by the ante handler and the precompile guard, whose gas must not depend on
// them.
func (k Keeper) GetEVMLimits(ctx sdk.Context) types.EVMLimits {
	free := ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	bz := free.KVStore(k.storeKey).Get(types.EVMLimitsKey)
	var l types.EVMLimits
	if bz == nil {
		return l
	}
	if err := l.Unmarshal(bz); err != nil {
		k.logger.Error("undecodable EVM limits, using the defaults", "error", err)
		return types.EVMLimits{}
	}
	return l
}

// SetEVMLimits stores the limits.
func (k Keeper) SetEVMLimits(ctx sdk.Context, l types.EVMLimits) error {
	if err := l.Validate(); err != nil {
		return err
	}
	bz, err := l.Marshal()
	if err != nil {
		return err
	}
	ctx.KVStore(k.storeKey).Set(types.EVMLimitsKey, bz)
	return nil
}

// evmLimitsMsgServer implements the EVMLimitsMsg service.
type evmLimitsMsgServer struct {
	keeper Keeper
}

// NewEVMLimitsMsgServer returns the EVMLimitsMsg service implementation.
func NewEVMLimitsMsgServer(k Keeper) types.EVMLimitsMsgServer {
	return &evmLimitsMsgServer{keeper: k}
}

// UpdateEVMLimits sets the EVM execution limits. Governance only, and only
// once a switch that reads them is on.
func (s *evmLimitsMsgServer) UpdateEVMLimits(goCtx context.Context, msg *types.MsgUpdateEVMLimits) (*types.MsgUpdateEVMLimitsResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if err := govauth.Assert(msg.Authority); err != nil {
		return nil, err
	}
	if !s.keeper.ProtocolFeatureEnabled(ctx, types.FeatureEVMTxGasCap) &&
		!s.keeper.ProtocolFeatureEnabled(ctx, types.FeatureEVMPrecompileInputCanonical) {
		return nil, fmt.Errorf("EVM limits are not enabled on this chain yet")
	}
	var l types.EVMLimits
	if msg.Limits != nil {
		l = *msg.Limits
	}
	if err := s.keeper.SetEVMLimits(ctx, l); err != nil {
		return nil, err
	}
	ctx.EventManager().EmitEvent(sdk.NewEvent("pqc_evm_limits_updated",
		sdk.NewAttribute("tx_max_gas", fmt.Sprint(l.TxMaxGasOrDefault())),
		sdk.NewAttribute("precompile_input_max_bytes", fmt.Sprint(l.PrecompileInputMaxBytesOrDefault())),
	))
	return &types.MsgUpdateEVMLimitsResponse{}, nil
}

// evmLimitsQueryServer implements the EVMLimitsQuery service.
type evmLimitsQueryServer struct {
	keeper Keeper
}

// NewEVMLimitsQueryServer returns the EVMLimitsQuery service implementation.
func NewEVMLimitsQueryServer(k Keeper) types.EVMLimitsQueryServer {
	return &evmLimitsQueryServer{keeper: k}
}

// EVMLimits returns the limits governance set and the ones in force.
func (s *evmLimitsQueryServer) EVMLimits(goCtx context.Context, _ *types.QueryEVMLimitsRequest) (*types.QueryEVMLimitsResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	l := s.keeper.GetEVMLimits(ctx)
	return &types.QueryEVMLimitsResponse{
		Limits:                  &l,
		TxMaxGas:                l.TxMaxGasOrDefault(),
		PrecompileInputMaxBytes: l.PrecompileInputMaxBytesOrDefault(),
	}, nil
}

// storedEVMLimits returns the limits governance set, nil when none were.
func (k Keeper) storedEVMLimits(ctx sdk.Context) *types.EVMLimits {
	if !ctx.KVStore(k.storeKey).Has(types.EVMLimitsKey) {
		return nil
	}
	l := k.GetEVMLimits(ctx)
	return &l
}
