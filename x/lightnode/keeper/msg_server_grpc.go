package keeper

import (
	"context"
	"fmt"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/lightnode/types"
)

// msgServer adapts the keeper's business methods to the proto-generated
// MsgServer interface so lightnode transactions route through the msg router.
type msgServer struct {
	keeper Keeper
}

// NewMsgServer returns a MsgServer backed by the lightnode keeper.
func NewMsgServer(k Keeper) types.MsgServer {
	return msgServer{keeper: k}
}

var _ types.MsgServer = msgServer{}

func (s msgServer) RegisterLightNode(goCtx context.Context, msg *types.MsgRegisterLightNode) (*types.MsgRegisterLightNodeResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	info := types.LightNodeInfo{
		Address:      msg.Operator,
		NodeType:     types.NodeType(msg.NodeType),
		Version:      msg.Version,
		Capabilities: msg.Capabilities,
		Status:       types.NodeStatusActive,
	}
	if err := s.keeper.RegisterLightNode(ctx, info); err != nil {
		return nil, err
	}
	return &types.MsgRegisterLightNodeResponse{}, nil
}

func (s msgServer) Heartbeat(goCtx context.Context, msg *types.MsgHeartbeat) (*types.MsgHeartbeatResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if err := s.keeper.RecordHeartbeat(ctx, msg.Operator, ctx.BlockHeight()); err != nil {
		return nil, err
	}
	return &types.MsgHeartbeatResponse{}, nil
}

func (s msgServer) DeregisterLightNode(goCtx context.Context, msg *types.MsgDeregisterLightNode) (*types.MsgDeregisterLightNodeResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if err := s.keeper.DeregisterLightNode(ctx, msg.Operator); err != nil {
		return nil, err
	}
	return &types.MsgDeregisterLightNodeResponse{}, nil
}

func (s msgServer) ClaimLightNodeRewards(goCtx context.Context, msg *types.MsgClaimLightNodeRewards) (*types.MsgClaimLightNodeRewardsResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	if _, err := s.keeper.ClaimRewards(ctx, msg.Operator); err != nil {
		return nil, err
	}
	return &types.MsgClaimLightNodeRewardsResponse{}, nil
}

func (s msgServer) ReleaseReserve(goCtx context.Context, msg *types.MsgReleaseLightNodeReserve) (*types.MsgReleaseLightNodeReserveResponse, error) {
	if msg.Authority != s.keeper.Authority() {
		return nil, types.ErrUnauthorized.Wrapf("expected %s, got %s", s.keeper.Authority(), msg.Authority)
	}
	amount, ok := math.NewIntFromString(msg.Amount)
	if !ok {
		return nil, types.ErrInvalidParams.Wrapf("invalid amount %q", msg.Amount)
	}
	ctx := sdk.UnwrapSDKContext(goCtx)
	if err := s.keeper.ReleaseReserve(ctx, amount, msg.Destination); err != nil {
		return nil, fmt.Errorf("release lightnode reserve: %w", err)
	}
	return &types.MsgReleaseLightNodeReserveResponse{}, nil
}
