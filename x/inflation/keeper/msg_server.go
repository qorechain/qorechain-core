package keeper

import (
	"context"
	"fmt"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/inflation/types"
)

type msgServer struct{ k Keeper }

// NewMsgServerImpl returns the inflation module's Msg service implementation.
func NewMsgServerImpl(k Keeper) types.MsgServer { return &msgServer{k: k} }

var _ types.MsgServer = (*msgServer)(nil)

// UpdateParams replaces the inflation parameters. Governance-only.
//
// Before this existed the schedule was hard-coded and changing the emission
// rate meant shipping a binary. The parameters are stored as JSON, so a change
// here takes effect at the next epoch boundary with no state migration.
func (s msgServer) UpdateParams(goCtx context.Context, msg *types.MsgUpdateParams) (*types.MsgUpdateParamsResponse, error) {
	if msg == nil {
		return nil, fmt.Errorf("nil message")
	}
	if msg.Authority != s.k.Authority() {
		return nil, fmt.Errorf("invalid authority: expected %s, got %s", s.k.Authority(), msg.Authority)
	}

	// ToParams folds a negative amount into "unset" (OptionalInt), so a
	// proposal asking for a negative emission cap passed as one asking for no
	// cap at all, and was refused only while a cap was stored
	//. Refuse it as sent. ValidateBasic is left as it was:
	// it runs in DeliverTx and would change how the chain's history replays.
	// No proposal on either network ever carried a negative amount.
	if !msg.MaxTotalEmission.IsNil() && msg.MaxTotalEmission.IsNegative() {
		return nil, types.ErrInvalidParams.Wrapf("max_total_emission must not be negative, got %s", msg.MaxTotalEmission)
	}
	if !msg.FixedEpochEmission.IsNil() && msg.FixedEpochEmission.IsNegative() {
		return nil, types.ErrInvalidParams.Wrapf("fixed_epoch_emission must not be negative, got %s", msg.FixedEpochEmission)
	}

	params := msg.ToParams()
	if err := params.Validate(); err != nil {
		return nil, fmt.Errorf("invalid params: %w", err)
	}

	ctx := sdk.UnwrapSDKContext(goCtx)
	// Below inflation-target-apy the mode and its target do not exist: the
	// previous binary cannot even decode the field, so nothing of it may
	// reach the store.
	if TargetAPYEnabled == nil || !TargetAPYEnabled(ctx) {
		if params.Mode() == types.EmissionModeTargetAPY || params.TargetAPYBps != 0 {
			return nil, types.ErrInvalidParams.Wrapf("emission mode %q is not active on this chain yet", types.EmissionModeTargetAPY)
		}
	}
	prev := s.k.GetParams(ctx)
	if EmissionCapGuardEnabled != nil && EmissionCapGuardEnabled(ctx) {
		if err := checkCapKept(prev, params, s.k.GetEpochInfo(ctx).TotalMinted); err != nil {
			return nil, err
		}
	}
	if err := s.k.SetParams(ctx, params); err != nil {
		return nil, fmt.Errorf("failed to set params: %w", err)
	}

	s.k.Logger().Info("inflation params updated by governance",
		"mode", params.Mode(), "previous_mode", prev.Mode(),
		"fixed_epoch_emission", params.FixedEmission().String(),
		"max_total_emission", params.EmissionCap().String(),
		"target_apy_bps", params.TargetAPYBps,
		"epoch_length", params.EpochLength, "enabled", params.Enabled,
		"height", ctx.BlockHeight(),
	)
	ctx.EventManager().EmitEvent(sdk.NewEvent(
		"inflation_params_updated",
		sdk.NewAttribute("mode", params.Mode()),
		sdk.NewAttribute("fixed_epoch_emission", params.FixedEmission().String()),
		sdk.NewAttribute("max_total_emission", params.EmissionCap().String()),
	))
	return &types.MsgUpdateParamsResponse{}, nil
}

// EmissionCapGuardEnabled answers, per block and from chain state, whether an
// update may drop the stored emission cap (FeatureInflationEmissionCapGuard,
// v3.2.2). Unset or false is the historical behaviour. Wired by the
// application to the protocol-feature record.
var EmissionCapGuardEnabled func(ctx sdk.Context) bool

// checkCapKept refuses an update that would silently remove or undercut a
// stored emission cap.
//
// MsgUpdateParams replaces the parameters wholesale, and max_total_emission
// maps zero to "unset", which means uncapped. So a proposal that simply forgot
// the field removed the 114,285,714 QOR ceiling the v3.1.94 release set. Once a
// cap is stored it can be raised (a larger value), lowered to anything not
// below what is already minted, or set equal to it to stop emission; stopping
// is also possible with enabled=false. Removing it needs an explicit large
// value, which a voter can read in the proposal.
func checkCapKept(prev, next types.Params, totalMinted math.Int) error {
	prevCap := prev.EmissionCap()
	if !prevCap.IsPositive() {
		return nil
	}
	nextCap := next.EmissionCap()
	if !nextCap.IsPositive() {
		return types.ErrEmissionCapRemoved.Wrapf(
			"max_total_emission is zero or omitted, which would remove the stored cap of %s uqor; "+
				"set it explicitly (a larger value raises the cap, %s stops emission)",
			prevCap, totalMinted)
	}
	if totalMinted.IsNil() {
		totalMinted = math.ZeroInt()
	}
	if nextCap.LT(totalMinted) {
		return types.ErrEmissionCapRemoved.Wrapf(
			"max_total_emission %s is below the %s uqor already minted; the lowest accepted value is %s, which stops emission",
			nextCap, totalMinted, totalMinted)
	}
	return nil
}
