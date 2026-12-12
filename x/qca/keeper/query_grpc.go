package keeper

import (
	"context"
	"encoding/json"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/qca/types"
)

// queryServer implements the proto-generated qca Query service.
type queryServer struct {
	keeper Keeper
}

// NewQueryServer returns a QueryServer backed by the qca keeper.
func NewQueryServer(k Keeper) types.QueryServer {
	return queryServer{keeper: k}
}

var _ types.QueryServer = queryServer{}

func (q queryServer) Config(goCtx context.Context, _ *types.QueryConfigRequest) (*types.QueryConfigResponse, error) {
	ctx := sdk.UnwrapSDKContext(goCtx)
	c := q.keeper.GetConfig(ctx)
	return &types.QueryConfigResponse{
		UseReputationWeighting: c.UseReputationWeighting,
		MinReputationScore:     c.MinReputationScore,

		PoolClassificationInterval: c.PoolConfig.ClassificationInterval,
		PoolWeightRpos:             c.PoolConfig.WeightRPoS,
		PoolWeightDpos:             c.PoolConfig.WeightDPoS,
		PoolMinDelegationDpos:      c.PoolConfig.MinDelegationDPoS,
		PoolRepPercentileRpos:      c.PoolConfig.RepPercentileRPoS,

		BondingAlpha:           c.BondingCurveConfig.Alpha,
		BondingBeta:            c.BondingCurveConfig.Beta,
		BondingPhaseMultiplier: c.BondingCurveConfig.PhaseMultiplier,

		SlashingBaseRate:         c.SlashingConfig.BaseRate,
		SlashingEscalationFactor: c.SlashingConfig.EscalationFactor,
		SlashingMaxPenalty:       c.SlashingConfig.MaxPenalty,
		SlashingDecayHalflife:    c.SlashingConfig.DecayHalflife,

		QdrwEnabled:          c.QDRWConfig.Enabled,
		QdrwXqoreMultiplier:  c.QDRWConfig.XQOREMultiplier,
		QdrwRepMinMultiplier: c.QDRWConfig.RepMinMultiplier,
		QdrwRepMaxMultiplier: c.QDRWConfig.RepMaxMultiplier,
	}, nil
}

// PoolClassification returns the consensus pool a validator is assigned to,
// read from the stored classification (both builds).
func (q queryServer) PoolClassification(goCtx context.Context, req *types.QueryPoolClassificationRequest) (*types.QueryPoolClassificationResponse, error) {
	if req == nil || req.Validator == "" {
		return nil, status.Error(codes.InvalidArgument, "validator is required")
	}
	ctx := sdk.UnwrapSDKContext(goCtx)
	bz := ctx.KVStore(q.keeper.storeKey).Get(types.PoolClassificationKey(req.Validator))
	if bz == nil {
		return &types.QueryPoolClassificationResponse{Validator: req.Validator}, nil
	}
	var pc types.PoolClassification
	if err := json.Unmarshal(bz, &pc); err != nil {
		return nil, status.Errorf(codes.Internal, "stored pool classification: %v", err)
	}
	return &types.QueryPoolClassificationResponse{
		Found: true, Validator: pc.ValidatorAddr, Pool: pc.Pool.String(), AssignedAt: pc.AssignedAt,
	}, nil
}
