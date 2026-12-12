package keeper

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/lightnode/types"
)

// queryServer implements the proto-generated lightnode Query service.
type queryServer struct {
	keeper Keeper
}

// NewQueryServer returns a QueryServer backed by the lightnode keeper.
func NewQueryServer(k Keeper) types.QueryServer {
	return queryServer{keeper: k}
}

var _ types.QueryServer = queryServer{}

func (q queryServer) toView(ctx sdk.Context, n types.LightNodeInfo) *types.LightNodeView {
	return &types.LightNodeView{
		Address:            n.Address,
		NodeType:           string(n.NodeType),
		Version:            n.Version,
		Capabilities:       n.Capabilities,
		Status:             string(n.Status),
		RegisteredAt:       n.RegisteredAt,
		LastHeartbeat:      n.LastHeartbeat,
		TotalHeartbeats:    n.TotalHeartbeats,
		ExpectedHeartbeats: n.ExpectedHeartbeats,
		// Report the operator's REAL bonded stake, not the self-reported value.
		DelegatedStake:           q.keeper.GetOperatorStake(ctx, n.Address).String(),
		AccumulatedRewards:       n.AccumulatedRewards,
		InitialHeartbeatInterval: n.InitialHeartbeatInterval,
	}
}

func (q queryServer) LightNode(goCtx context.Context, req *types.QueryLightNodeRequest) (*types.QueryLightNodeResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	n, found := q.keeper.GetLightNode(ctx, req.Address)
	if !found {
		return &types.QueryLightNodeResponse{Found: false}, nil
	}
	return &types.QueryLightNodeResponse{Node: q.toView(ctx, n), Found: true}, nil
}

func (q queryServer) LightNodes(goCtx context.Context, _ *types.QueryLightNodesRequest) (*types.QueryLightNodesResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	all := q.keeper.GetAllLightNodes(ctx)
	out := make([]*types.LightNodeView, 0, len(all))
	for _, n := range all {
		out = append(out, q.toView(ctx, n))
	}
	return &types.QueryLightNodesResponse{Nodes: out}, nil
}

func (q queryServer) Params(goCtx context.Context, _ *types.QueryParamsRequest) (*types.QueryParamsResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	p := q.keeper.GetParams(ctx)
	return &types.QueryParamsResponse{
		RegistrationFee:      p.RegistrationFee.String(),
		HeartbeatInterval:    p.HeartbeatInterval,
		MinDelegatedStake:    p.MinDelegatedStake.String(),
		RewardShare:          p.RewardShare.String(),
		MinUptimeForRewards:  p.MinUptimeForRewards.String(),
		MaxLightNodes:        p.MaxLightNodes,
		HeartbeatGracePeriod: p.HeartbeatGracePeriod,
	}, nil
}

func (q queryServer) Rewards(goCtx context.Context, req *types.QueryRewardsRequest) (*types.QueryRewardsResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	return &types.QueryRewardsResponse{
		AccumulatedRewards: q.keeper.GetAccumulatedRewards(ctx, req.Address).String(),
	}, nil
}

func (q queryServer) Stats(goCtx context.Context, _ *types.QueryStatsRequest) (*types.QueryStatsResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	s := q.keeper.GetStats(ctx)
	return &types.QueryStatsResponse{
		TotalRegistered:  s.TotalRegistered,
		TotalActive:      s.TotalActive,
		TotalRewards:     s.TotalRewards.String(),
		LastRewardHeight: s.LastRewardHeight,
	}, nil
}

// RewardPool reports how the module account balance divides between the
// reserved pool, rewards owed to operators, and what is distributable next run.
func (q queryServer) RewardPool(goCtx context.Context, _ *types.QueryRewardPoolRequest) (*types.QueryRewardPoolResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	pool := q.keeper.GetRewardPool(ctx)
	return &types.QueryRewardPoolResponse{
		Balance:                  q.keeper.ModuleBalance(ctx).String(),
		Reserved:                 pool.Reserved.String(),
		Outstanding:              pool.Outstanding.String(),
		Payable:                  pool.Payable.String(),
		Distributable:            q.keeper.DistributableRewards(ctx).String(),
		MaxRewardPerBlockPerNode: q.keeper.GetParams(ctx).MaxRewardPerBlock().String(),
		MaxRewardPerMonthPerNode: q.keeper.GetParams(ctx).MaxRewardPerMonth().String(),
		Initialized:              pool.Initialized,
		MonthlyCapActive:         MonthlyCapEnabled != nil && MonthlyCapEnabled(ctx),
		LastDistributionTime:     pool.LastDistributionTime,
		LastDistributionHeight:   pool.LastDistributionHeight,
	}, nil
}
