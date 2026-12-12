package keeper

import (
	"context"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/burn/types"
)

// GRPCQueryServer implements the burn module's gRPC Query service, exposing
// read-only burn parameters and statistics. Combined with the gateway routes
// registered in module.go, this also serves the burn REST endpoints.
type GRPCQueryServer struct {
	keeper Keeper
}

// NewGRPCQueryServer returns a query server backed by the burn keeper.
func NewGRPCQueryServer(k Keeper) types.QueryServer {
	return &GRPCQueryServer{keeper: k}
}

var _ types.QueryServer = GRPCQueryServer{}

// Params returns the burn module parameters with decimals/ints string-encoded.
func (q GRPCQueryServer) Params(goCtx context.Context, _ *types.QueryParamsRequest) (*types.QueryParamsResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	p := q.keeper.GetParams(ctx)
	return &types.QueryParamsResponse{Params: &types.ParamsView{
		GasBurnRate:       p.GasBurnRate.String(),
		ContractCreateFee: p.ContractCreateFee.String(),
		AiServiceBurnRate: p.AIServiceBurnRate.String(),
		BridgeBurnRate:    p.BridgeBurnRate.String(),
		FailedTxBurnRate:  p.FailedTxBurnRate.String(),
		ValidatorShare:    p.ValidatorShare.String(),
		TreasuryShare:     p.TreasuryShare.String(),
		StakerShare:       p.StakerShare.String(),
		LightNodeShare:    p.LightNodeShare.String(),
		Enabled:           p.Enabled,
	}}, nil
}

// Stats returns aggregate burn statistics.
func (q GRPCQueryServer) Stats(goCtx context.Context, _ *types.QueryStatsRequest) (*types.QueryStatsResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	s := q.keeper.GetBurnStats(ctx)
	bySource := make(map[string]string, len(s.BurnsBySource))
	for src, amt := range s.BurnsBySource {
		bySource[string(src)] = amt.String()
	}
	return &types.QueryStatsResponse{Stats: &types.BurnStatsView{
		TotalBurned:    s.TotalBurned.String(),
		BurnsBySource:  bySource,
		LastBurnHeight: s.LastBurnHeight,
	}}, nil
}

// DefaultRecordsLimit and MaxRecordsLimit bound the Records query. Records
// accumulate one per burning block and are never pruned, so an uncapped limit
// let one public query walk and serialise the whole history.
// A larger limit is served as MaxRecordsLimit. Query-only, node-local.
const (
	DefaultRecordsLimit = 100
	MaxRecordsLimit     = 1000
)

// Records returns the most recent burn records (newest first). A zero/absent
// limit falls back to DefaultRecordsLimit; a limit above MaxRecordsLimit is
// clamped to it.
func (q GRPCQueryServer) Records(goCtx context.Context, req *types.QueryRecordsRequest) (*types.QueryRecordsResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	limit := DefaultRecordsLimit
	if req != nil && req.Limit > 0 {
		limit = MaxRecordsLimit
		if req.Limit < MaxRecordsLimit {
			limit = int(req.Limit)
		}
	}
	recs := q.keeper.GetBurnRecords(ctx, limit)
	views := make([]*types.BurnRecordView, 0, len(recs))
	for _, r := range recs {
		views = append(views, &types.BurnRecordView{
			Source: string(r.Source),
			Amount: r.Amount.String(),
			Height: r.Height,
			TxHash: r.TxHash,
		})
	}
	return &types.QueryRecordsResponse{Records: views}, nil
}

// Milestone returns the cumulative-TX milestone burn state.
func (q GRPCQueryServer) Milestone(goCtx context.Context, _ *types.QueryMilestoneRequest) (*types.QueryMilestoneResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	m := q.keeper.GetMilestoneState(ctx)
	return &types.QueryMilestoneResponse{State: &types.MilestoneStateView{
		CumulativeTxCount:  m.CumulativeTxCount,
		LastTriggeredIndex: int64(m.LastTriggeredIndex),
	}}, nil
}

// StrandedRewards returns the recorded staker share that backs no claim, and
// how much of it governance has already moved.
func (q GRPCQueryServer) StrandedRewards(goCtx context.Context, _ *types.QueryStrandedRewardsRequest) (*types.QueryStrandedRewardsResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	rec := q.keeper.GetStrandedRewards(ctx)
	return &types.QueryStrandedRewardsResponse{
		Reserved:       rec.Reserved.String(),
		Released:       rec.Released.String(),
		Initialized:    rec.Initialized,
		SnapshotHeight: rec.SnapshotHeight,
	}, nil
}
