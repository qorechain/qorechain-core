package qorjsonrpc

import (
	"context"
	"encoding/base64"
	"fmt"

	gogogrpc "github.com/cosmos/gogoproto/grpc"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/types/query"

	aatypes "github.com/qorechain/qorechain-core/x/abstractaccount/types"
	aitypes "github.com/qorechain/qorechain-core/x/ai/types"
	babylontypes "github.com/qorechain/qorechain-core/x/babylon/types"
	bridgetypes "github.com/qorechain/qorechain-core/x/bridge/types"
	burntypes "github.com/qorechain/qorechain-core/x/burn/types"
	crossvmtypes "github.com/qorechain/qorechain-core/x/crossvm/types"
	fairblocktypes "github.com/qorechain/qorechain-core/x/fairblock/types"
	gatypes "github.com/qorechain/qorechain-core/x/gasabstraction/types"
	inflationtypes "github.com/qorechain/qorechain-core/x/inflation/types"
	multilayertypes "github.com/qorechain/qorechain-core/x/multilayer/types"
	pqctypes "github.com/qorechain/qorechain-core/x/pqc/types"
	qcatypes "github.com/qorechain/qorechain-core/x/qca/types"
	rdktypes "github.com/qorechain/qorechain-core/x/rdk/types"
	reputationtypes "github.com/qorechain/qorechain-core/x/reputation/types"
	rltypes "github.com/qorechain/qorechain-core/x/rlconsensus/types"
	xqoretypes "github.com/qorechain/qorechain-core/x/xqore/types"
)

func init() {
	AddService(func(clientCtx client.Context) interface{} {
		return NewModulesAPI(clientCtx)
	})
}

// ModulesAPI serves the qor_ methods the QoreChain SDK documents, each from
// the module's own gRPC query (read-only, node-local). The answer is the
// query's response as JSON.
type ModulesAPI struct {
	conn gogogrpc.ClientConn
}

// NewModulesAPI builds the service on the node's client context (its gRPC
// client, or ABCI query without one).
func NewModulesAPI(clientCtx client.Context) *ModulesAPI {
	return &ModulesAPI{conn: clientCtx}
}

func required(name, v string) error {
	if v == "" {
		return fmt.Errorf("%s is required", name)
	}
	return nil
}

// GetPQCKeyStatus is qor_getPQCKeyStatus: the post-quantum key record of an
// address (x/pqc Account).
func (a *ModulesAPI) GetPQCKeyStatus(ctx context.Context, address string) (interface{}, error) {
	if err := required("address", address); err != nil {
		return nil, err
	}
	return pqctypes.NewQueryClient(a.conn).Account(ctx, &pqctypes.QueryAccountRequest{Address: address})
}

// GetHybridSignatureMode is qor_getHybridSignatureMode: the x/pqc parameters,
// which carry the hybrid signature mode.
func (a *ModulesAPI) GetHybridSignatureMode(ctx context.Context) (interface{}, error) {
	return pqctypes.NewQueryClient(a.conn).Params(ctx, &pqctypes.QueryParamsRequest{})
}

// GetAIStats is qor_getAIStats (x/ai Stats).
func (a *ModulesAPI) GetAIStats(ctx context.Context) (interface{}, error) {
	return aitypes.NewQueryClient(a.conn).Stats(ctx, &aitypes.QueryStatsRequest{})
}

// GetCrossVMMessage is qor_getCrossVMMessage (x/crossvm Message).
func (a *ModulesAPI) GetCrossVMMessage(ctx context.Context, id string) (interface{}, error) {
	if err := required("message id", id); err != nil {
		return nil, err
	}
	return crossvmtypes.NewQueryClient(a.conn).Message(ctx, &crossvmtypes.QueryMessageRequest{Id: id})
}

// GetReputationScore is qor_getReputationScore (x/reputation Reputation).
func (a *ModulesAPI) GetReputationScore(ctx context.Context, validator string) (interface{}, error) {
	if err := required("validator", validator); err != nil {
		return nil, err
	}
	return reputationtypes.NewQueryClient(a.conn).Reputation(ctx, &reputationtypes.QueryReputationRequest{ValidatorAddress: validator})
}

// GetLayerInfo is qor_getLayerInfo (x/multilayer Layer).
func (a *ModulesAPI) GetLayerInfo(ctx context.Context, layerID string) (interface{}, error) {
	if err := required("layer id", layerID); err != nil {
		return nil, err
	}
	return multilayertypes.NewQueryClient(a.conn).Layer(ctx, &multilayertypes.QueryLayerRequest{LayerId: layerID})
}

// GetBridgeStatus is qor_getBridgeStatus (x/bridge ChainConfig).
func (a *ModulesAPI) GetBridgeStatus(ctx context.Context, chainID string) (interface{}, error) {
	if err := required("chain id", chainID); err != nil {
		return nil, err
	}
	return bridgetypes.NewQueryClient(a.conn).ChainConfig(ctx, &bridgetypes.QueryChainConfigRequest{ChainId: chainID})
}

// GetRLAgentStatus is qor_getRLAgentStatus (x/rlconsensus AgentStatus).
func (a *ModulesAPI) GetRLAgentStatus(ctx context.Context) (interface{}, error) {
	return rltypes.NewQueryClient(a.conn).AgentStatus(ctx, &rltypes.QueryAgentStatusRequest{})
}

// GetRLObservation is qor_getRLObservation (x/rlconsensus Observation).
func (a *ModulesAPI) GetRLObservation(ctx context.Context) (interface{}, error) {
	return rltypes.NewQueryClient(a.conn).Observation(ctx, &rltypes.QueryObservationRequest{})
}

// GetRLReward is qor_getRLReward (x/rlconsensus Reward).
func (a *ModulesAPI) GetRLReward(ctx context.Context) (interface{}, error) {
	return rltypes.NewQueryClient(a.conn).Reward(ctx, &rltypes.QueryRewardRequest{})
}

// GetBurnStats is qor_getBurnStats (x/burn Stats).
func (a *ModulesAPI) GetBurnStats(ctx context.Context) (interface{}, error) {
	return burntypes.NewQueryClient(a.conn).Stats(ctx, &burntypes.QueryStatsRequest{})
}

// GetInflationRate is qor_getInflationRate: the current annual rate and
// what the next epoch would mint (x/inflation Rate, as
// /qorechain/inflation/v1/rate).
func (a *ModulesAPI) GetInflationRate(ctx context.Context) (interface{}, error) {
	return inflationtypes.NewQueryClient(a.conn).Rate(ctx, &inflationtypes.QueryRateRequest{})
}

// TokenomicsOverviewResult is the qor_getTokenomicsOverview answer.
type TokenomicsOverviewResult struct {
	Burn      interface{} `json:"burn"`
	Inflation interface{} `json:"inflation"`
	XQORE     interface{} `json:"xqore"`
}

// GetTokenomicsOverview is qor_getTokenomicsOverview: burn statistics and
// inflation together.
func (a *ModulesAPI) GetTokenomicsOverview(ctx context.Context) (*TokenomicsOverviewResult, error) {
	burn, err := a.GetBurnStats(ctx)
	if err != nil {
		return nil, err
	}
	infl, err := a.GetInflationRate(ctx)
	if err != nil {
		return nil, err
	}
	xq, err := xqoretypes.NewQueryClient(a.conn).Totals(ctx, &xqoretypes.QueryTotalsRequest{})
	if err != nil {
		return nil, err
	}
	return &TokenomicsOverviewResult{Burn: burn, Inflation: infl, XQORE: xq}, nil
}

// GetRollupStatus is qor_getRollupStatus (x/rdk Rollup).
func (a *ModulesAPI) GetRollupStatus(ctx context.Context, rollupID string) (interface{}, error) {
	if err := required("rollup id", rollupID); err != nil {
		return nil, err
	}
	return rdktypes.NewQueryClient(a.conn).Rollup(ctx, &rdktypes.QueryRollupRequest{RollupId: rollupID})
}

// ListRollups is qor_listRollups (x/rdk Rollups).
func (a *ModulesAPI) ListRollups(ctx context.Context) (interface{}, error) {
	return rdktypes.NewQueryClient(a.conn).Rollups(ctx, &rdktypes.QueryRollupsRequest{})
}

// GetSettlementBatch is qor_getSettlementBatch (x/rdk Batch).
func (a *ModulesAPI) GetSettlementBatch(ctx context.Context, rollupID string, batchIndex uint64) (interface{}, error) {
	if err := required("rollup id", rollupID); err != nil {
		return nil, err
	}
	return rdktypes.NewQueryClient(a.conn).Batch(ctx, &rdktypes.QueryBatchRequest{RollupId: rollupID, BatchIndex: batchIndex})
}

// GetDABlobStatus is qor_getDABlobStatus (x/rdk Blob).
func (a *ModulesAPI) GetDABlobStatus(ctx context.Context, rollupID string, blobIndex uint64) (interface{}, error) {
	if err := required("rollup id", rollupID); err != nil {
		return nil, err
	}
	return rdktypes.NewQueryClient(a.conn).Blob(ctx, &rdktypes.QueryBlobRequest{RollupId: rollupID, BlobIndex: blobIndex})
}

// GetAbstractAccount is qor_getAbstractAccount (x/abstractaccount Account).
func (a *ModulesAPI) GetAbstractAccount(ctx context.Context, address string) (interface{}, error) {
	if err := required("address", address); err != nil {
		return nil, err
	}
	return aatypes.NewQueryClient(a.conn).Account(ctx, &aatypes.QueryAccountRequest{Address: address})
}

// GetGasAbstractionConfig is qor_getGasAbstractionConfig (x/gasabstraction Config).
func (a *ModulesAPI) GetGasAbstractionConfig(ctx context.Context) (interface{}, error) {
	return gatypes.NewQueryClient(a.conn).Config(ctx, &gatypes.QueryConfigRequest{})
}

// GetXQOREPosition is qor_getXQOREPosition (x/xqore Position).
func (a *ModulesAPI) GetXQOREPosition(ctx context.Context, address string) (interface{}, error) {
	if err := required("address", address); err != nil {
		return nil, err
	}
	return xqoretypes.NewQueryClient(a.conn).Position(ctx, &xqoretypes.QueryPositionRequest{Address: address})
}

// GetPoolClassification is qor_getPoolClassification (x/qca PoolClassification).
func (a *ModulesAPI) GetPoolClassification(ctx context.Context, validator string) (interface{}, error) {
	if err := required("validator", validator); err != nil {
		return nil, err
	}
	return qcatypes.NewQueryClient(a.conn).PoolClassification(ctx, &qcatypes.QueryPoolClassificationRequest{Validator: validator})
}

// SuggestRollupProfile is qor_suggestRollupProfile (x/rdk SuggestProfile).
func (a *ModulesAPI) SuggestRollupProfile(ctx context.Context, useCase string) (interface{}, error) {
	if err := required("use case", useCase); err != nil {
		return nil, err
	}
	return rdktypes.NewQueryClient(a.conn).SuggestProfile(ctx, &rdktypes.QuerySuggestProfileRequest{UseCase: useCase})
}

// GetBTCStakingPosition is qor_getBTCStakingPosition: the BTC restaking
// positions of a staker address (x/babylon StakingPositions), one page at a
// time. The optional second parameter is the page key: the base64
// pagination.next_key of the previous answer; without it the first page is
// returned.
func (a *ModulesAPI) GetBTCStakingPosition(ctx context.Context, address string, pageKey *string) (interface{}, error) {
	if err := required("address", address); err != nil {
		return nil, err
	}
	req := &babylontypes.QueryStakingPositionsRequest{Address: address}
	if pageKey != nil && *pageKey != "" {
		key, err := base64.StdEncoding.DecodeString(*pageKey)
		if err != nil {
			return nil, fmt.Errorf("page key: %w", err)
		}
		req.Pagination = &query.PageRequest{Key: key}
	}
	return babylontypes.NewQueryClient(a.conn).StakingPositions(ctx, req)
}

// GetFairBlockStatus is qor_getFairBlockStatus (x/fairblock Config).
func (a *ModulesAPI) GetFairBlockStatus(ctx context.Context) (interface{}, error) {
	return fairblocktypes.NewQueryClient(a.conn).Config(ctx, &fairblocktypes.QueryConfigRequest{})
}

// LaneConfiguration returns the node's transaction lanes; set by the
// application (static configuration, no chain state).
var LaneConfiguration func() interface{}

// GetLaneConfiguration is qor_getLaneConfiguration: the transaction lanes
// this node's mempool runs with.
func (a *ModulesAPI) GetLaneConfiguration(context.Context) (interface{}, error) {
	if LaneConfiguration == nil {
		return []interface{}{}, nil
	}
	return LaneConfiguration(), nil
}
