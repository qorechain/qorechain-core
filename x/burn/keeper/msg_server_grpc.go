package keeper

import (
	"context"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/burn/types"
)

type msgServer struct {
	keeper    Keeper
	authority string
}

// NewMsgServerImpl returns the burn module's Msg service, gated on the
// governance authority.
func NewMsgServerImpl(k Keeper, authority string) types.MsgServer {
	return msgServer{keeper: k, authority: authority}
}

var _ types.MsgServer = msgServer{}

// ReleaseStrandedRewards moves part of the recorded stranded staker share to a
// destination named by the proposal. Governance only: nobody earned these
// coins, so where they go is a decision rather than a race.
func (s msgServer) ReleaseStrandedRewards(goCtx context.Context, msg *types.MsgReleaseStrandedRewards) (*types.MsgReleaseStrandedRewardsResponse, error) {
	if err := msg.ValidateBasic(); err != nil {
		return nil, err
	}
	if msg.Authority != s.authority {
		return nil, types.ErrUnauthorized.Wrapf(
			"expected %s, got %s", s.authority, msg.Authority)
	}
	amount, ok := math.NewIntFromString(msg.Amount)
	if !ok {
		return nil, types.ErrInvalidAmount.Wrapf("amount %q is not an integer", msg.Amount)
	}
	ctx := sdk.UnwrapSDKContext(goCtx)
	if err := s.keeper.ReleaseStranded(ctx, amount, msg.Destination); err != nil {
		return nil, err
	}
	return &types.MsgReleaseStrandedRewardsResponse{}, nil
}
