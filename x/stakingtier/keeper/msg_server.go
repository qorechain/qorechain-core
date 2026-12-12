package keeper

import (
	"context"
	"strconv"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/govauth"
	"github.com/qorechain/qorechain-core/x/stakingtier/types"
)

type msgServer struct{ k Keeper }

// NewMsgServer returns the stakingtier Msg service.
func NewMsgServer(k Keeper) types.MsgServer { return msgServer{k: k} }

var _ types.MsgServer = msgServer{}

func (s msgServer) LockDelegation(goCtx context.Context, msg *types.MsgLockDelegation) (*types.MsgLockDelegationResponse, error) {
	lock, err := s.k.LockDelegation(sdk.UnwrapSDKContext(goCtx), msg)
	if err != nil {
		return nil, err
	}
	return &types.MsgLockDelegationResponse{LockId: lock.ID, EndTime: lock.EndTime}, nil
}

func (s msgServer) UnlockEarly(goCtx context.Context, msg *types.MsgUnlockEarly) (*types.MsgUnlockEarlyResponse, error) {
	penalty, forfeited, err := s.k.UnlockEarly(sdk.UnwrapSDKContext(goCtx), msg)
	if err != nil {
		return nil, err
	}
	return &types.MsgUnlockEarlyResponse{PenaltyBurned: penalty.String(), BonusForfeited: forfeited.String()}, nil
}

func (s msgServer) ClaimBonus(goCtx context.Context, msg *types.MsgClaimBonus) (*types.MsgClaimBonusResponse, error) {
	amount, err := s.k.ClaimBonus(sdk.UnwrapSDKContext(goCtx), msg.Holder)
	if err != nil {
		return nil, err
	}
	return &types.MsgClaimBonusResponse{Amount: amount.String()}, nil
}

// UpdateParams replaces the parameters. Governance-only: the authority field
// is whatever the signer wrote, so it is checked against the governance module
// account, not trusted.
func (s msgServer) UpdateParams(goCtx context.Context, msg *types.MsgUpdateParams) (*types.MsgUpdateParamsResponse, error) {
	if err := govauth.Assert(msg.Authority); err != nil {
		return nil, err
	}
	ctx := sdk.UnwrapSDKContext(goCtx)
	if !featureOn(ctx) {
		return nil, types.ErrFeatureNotActive
	}
	params := msg.ToParams()
	if err := s.k.SetParams(ctx, params); err != nil {
		return nil, err
	}
	ctx.EventManager().EmitEvent(sdk.NewEvent(types.EventTypeParamsUpdated,
		sdk.NewAttribute("enabled", strconv.FormatBool(params.Enabled)),
		sdk.NewAttribute("max_total_apy_bps", strconv.FormatUint(uint64(params.MaxTotalAPYBps), 10)),
	))
	return &types.MsgUpdateParamsResponse{}, nil
}
