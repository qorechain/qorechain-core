package keeper

import (
	"encoding/json"
	"fmt"
	"sort"

	sdkmath "cosmossdk.io/math"

	"cosmossdk.io/log"
	storetypes "cosmossdk.io/store/types"

	"github.com/cosmos/cosmos-sdk/codec"
	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingkeeper "github.com/cosmos/cosmos-sdk/x/staking/keeper"

	"cosmossdk.io/core/comet"

	"github.com/qorechain/qorechain-core/x/reputation/types"
	"github.com/qorechain/qorechain-core/x/rlconsensus/mathutil"
)

// maxHistoricalBlocks is the maximum number of historical score entries
// retained per validator. Older entries are pruned during recording.
const maxHistoricalBlocks int64 = 1000

// Keeper manages the x/reputation module state.
type Keeper struct {
	cdc           codec.Codec
	storeKey      storetypes.StoreKey
	stakingKeeper *stakingkeeper.Keeper
	logger        log.Logger

	// staking is what the scoring reads from x/staking (set from stakingKeeper
	// when there is one; tests substitute their own).
	staking StakingReader
	// slashing is what the scoring reads from x/slashing (scoring v2).
	slashing SlashingReader
	// scoringV2 answers, per block and from chain state, whether the scoring
	// fixed in v3.2.2 is on (see scoring_v2.go). Nil means off, which keeps
	// the historical EndBlocker byte for byte.
	scoringV2 func(ctx sdk.Context) bool
	// proposalStillVoting reports whether a proposal is still in its voting
	// period (scoring v2). x/gov calls AfterProposalVotingPeriodEnded also
	// when a failed expedited proposal is converted to a regular one and
	// keeps its votes open; that call must not settle participation.
	proposalStillVoting func(ctx sdk.Context, proposalID uint64) bool
	// govPartComplete answers, per block and from chain state, whether
	// scoring v2 keeps the participation and slashes of a validator that has
	// no record yet (reputation-gov-participation-complete).
	// Nil means off.
	govPartComplete func(ctx sdk.Context) bool
	// govPartQuorum answers, per block and from chain state, whether only
	// proposals that reached quorum count in the participation windows
	// (reputation-gov-participation-quorum). Nil means off.
	govPartQuorum func(ctx sdk.Context) bool
	// proposalReachedQuorum reports whether a proposal whose voting period
	// has ended reached quorum in its final tally. Read only with
	// govPartQuorum on.
	proposalReachedQuorum func(ctx sdk.Context, proposalID uint64) bool
}

// NewKeeper creates a new reputation keeper.
func NewKeeper(
	cdc codec.Codec,
	storeKey storetypes.StoreKey,
	stakingKeeper *stakingkeeper.Keeper,
	logger log.Logger,
) Keeper {
	k := Keeper{
		cdc:           cdc,
		storeKey:      storeKey,
		stakingKeeper: stakingKeeper,
		logger:        logger.With("module", types.ModuleName),
	}
	if stakingKeeper != nil {
		k.staking = stakingKeeper
	}
	return k
}

func (k Keeper) Logger() log.Logger { return k.logger }

// ---- Params ----

func (k Keeper) GetParams(ctx sdk.Context) types.ReputationParams {
	store := ctx.KVStore(k.storeKey)
	bz := store.Get(types.ParamsKey)
	if bz == nil {
		return types.DefaultReputationParams()
	}
	var params types.ReputationParams
	if err := json.Unmarshal(bz, &params); err != nil {
		return types.DefaultReputationParams()
	}
	return params
}

// SetParams validates and stores the parameters. An invalid set is refused and
// nothing is written. Its callers are InitGenesis, whose input
// genesis validation already holds to the same rule, and any future governance
// path.
func (k Keeper) SetParams(ctx sdk.Context, params types.ReputationParams) error {
	if err := params.Validate(); err != nil {
		return err
	}
	return k.setParams(ctx, params)
}

// SetParamsAsStored writes params without validating them. It exists only for
// the v3.2.2 upgrade handler, which rewrites the params already in the store
// with the rescoring interval made explicit: a historical handler must replay
// exactly as it ran, whatever the store held, so it must not start refusing
// here. Nothing else may call it.
func (k Keeper) SetParamsAsStored(ctx sdk.Context, params types.ReputationParams) error {
	return k.setParams(ctx, params)
}

func (k Keeper) setParams(ctx sdk.Context, params types.ReputationParams) error {
	store := ctx.KVStore(k.storeKey)
	bz, err := json.Marshal(params)
	if err != nil {
		return err
	}
	store.Set(types.ParamsKey, bz)
	return nil
}

// ---- Validator Reputation ----

func validatorKey(address string) []byte {
	return append(types.ValidatorPrefix, []byte(address)...)
}

func (k Keeper) GetValidatorReputation(ctx sdk.Context, address string) (types.ValidatorReputation, bool) {
	store := ctx.KVStore(k.storeKey)
	bz := store.Get(validatorKey(address))
	if bz == nil {
		return types.ValidatorReputation{}, false
	}
	var rep types.ValidatorReputation
	if err := json.Unmarshal(bz, &rep); err != nil {
		return types.ValidatorReputation{}, false
	}
	return rep, true
}

func (k Keeper) SetValidatorReputation(ctx sdk.Context, rep types.ValidatorReputation) {
	store := ctx.KVStore(k.storeKey)
	bz, err := json.Marshal(rep)
	if err != nil {
		k.logger.Error("failed to marshal validator reputation", "address", rep.Address, "error", err)
		return
	}
	store.Set(validatorKey(rep.Address), bz)
}

func (k Keeper) GetAllValidatorReputations(ctx sdk.Context) []types.ValidatorReputation {
	store := ctx.KVStore(k.storeKey)
	iter := storetypes.KVStorePrefixIterator(store, types.ValidatorPrefix)
	defer iter.Close()

	var reps []types.ValidatorReputation
	for ; iter.Valid(); iter.Next() {
		var rep types.ValidatorReputation
		if err := json.Unmarshal(iter.Value(), &rep); err != nil {
			continue
		}
		reps = append(reps, rep)
	}
	return reps
}

// ---- Scoring Logic ----

// CalculateReputation computes the composite reputation score per the whitepaper formula:
// R_i = α·S_i + β·P_i + γ·C_i + δ·T_i with time decay.
// Returns float64 to satisfy the ReputationReader interface used by other modules.
func (k Keeper) CalculateReputation(ctx sdk.Context, valAddr string) float64 {
	params := k.GetParams(ctx)
	if k.scoringV2Enabled(ctx) {
		return k.calculateReputationV2WithParams(ctx, valAddr, params)
	}
	return k.calculateReputationWithParams(ctx, valAddr, params)
}

// calculateReputationWithParams avoids redundant GetParams calls when computing
// scores in batch (e.g., during EndBlocker). It fetches the reputation from store.
func (k Keeper) calculateReputationWithParams(ctx sdk.Context, valAddr string, params types.ReputationParams) float64 {
	rep, found := k.GetValidatorReputation(ctx, valAddr)
	if !found {
		f, _ := params.ParamMinScore().Float64()
		return f
	}
	updated := k.calculateReputationFromExisting(ctx, rep, params)
	f, _ := updated.GetCompositeScoreDec().Float64()
	return f
}

// calculateReputationFromExisting computes the composite reputation score from
// an already-loaded ValidatorReputation, avoiding a redundant store read.
// All arithmetic uses LegacyDec; transcendental functions (exp, log) use float64
// intermediaries and convert back.
func (k Keeper) calculateReputationFromExisting(ctx sdk.Context, rep types.ValidatorReputation, params types.ReputationParams) types.ValidatorReputation {
	// Component scores (each normalized to 0.0-1.0)
	S := rep.GetStakeScoreDec()
	P := k.calculatePerformanceScore(rep)
	C := k.calculateContributionScore(rep)
	T := k.calculateTimeScore(ctx, rep)
	return k.composeReputation(ctx, rep, params, S, P, C, T)
}

// composeReputation applies the weighted formula and the time decay to the
// given components and returns the updated record.
func (k Keeper) composeReputation(ctx sdk.Context, rep types.ValidatorReputation, params types.ReputationParams, S, P, C, T sdkmath.LegacyDec) types.ValidatorReputation {
	// Parse weights
	alpha := params.ParamAlpha()
	beta := params.ParamBeta()
	gamma := params.ParamGamma()
	delta := params.ParamDelta()
	lambda := params.ParamLambda()
	minScore := params.ParamMinScore()

	// Composite: R_i = α·S_i + β·P_i + γ·C_i + δ·T_i
	composite := alpha.Mul(S).Add(beta.Mul(P)).Add(gamma.Mul(C)).Add(delta.Mul(T))

	// Time decay: R_new = R_old * exp(-Δt/λ) + R_calc * (1 - exp(-Δt/λ))
	elapsed := sdkmath.LegacyNewDec(ctx.BlockHeight() - rep.LastUpdatedHeight)
	if elapsed.IsNegative() {
		elapsed = sdkmath.LegacyZeroDec()
	}

	// Deterministic exp approximation using Taylor series (no float64)
	negRatio := elapsed.Neg().Quo(lambda)
	decayFactor := mathutil.ExpApprox(negRatio)

	oldComposite := rep.GetCompositeScoreDec()
	one := sdkmath.LegacyOneDec()
	smoothed := oldComposite.Mul(decayFactor).Add(composite.Mul(one.Sub(decayFactor)))

	// Enforce minimum
	if smoothed.LT(minScore) {
		smoothed = minScore
	}

	rep.StakeScore = S.String()
	rep.PerformanceScore = P.String()
	rep.ContributionScore = C.String()
	rep.TimeScore = T.String()
	rep.CompositeScore = smoothed.String()
	rep.LastUpdatedHeight = ctx.BlockHeight()

	return rep
}

func (k Keeper) calculatePerformanceScore(rep types.ValidatorReputation) sdkmath.LegacyDec {
	// Performance = uptime_blocks / (uptime_blocks + missed_blocks)
	total := rep.UptimeBlocks + rep.MissedBlocks
	if total == 0 {
		return sdkmath.LegacyNewDecWithPrec(5, 1) // 0.5 default for new validators
	}
	return sdkmath.LegacyNewDec(int64(rep.UptimeBlocks)).Quo(sdkmath.LegacyNewDec(int64(total)))
}

func (k Keeper) calculateContributionScore(rep types.ValidatorReputation) sdkmath.LegacyDec {
	// Contribution based on community votes, capped at 1.0
	if rep.CommunityVotes <= 0 {
		return sdkmath.LegacyZeroDec()
	}
	// Deterministic logarithmic scale using Taylor series (no float64)
	votesDec := sdkmath.LegacyNewDec(int64(rep.CommunityVotes))
	five := sdkmath.LegacyNewDec(5)
	raw := mathutil.TaylorLn1PlusX(votesDec).Quo(five)
	if raw.GT(sdkmath.LegacyOneDec()) {
		raw = sdkmath.LegacyOneDec()
	}
	return raw
}

func (k Keeper) calculateTimeScore(ctx sdk.Context, rep types.ValidatorReputation) sdkmath.LegacyDec {
	// Longevity bonus: longer participation = higher score
	blocks := ctx.BlockHeight() - rep.JoinedAtHeight
	if blocks <= 0 {
		return sdkmath.LegacyZeroDec()
	}
	// Deterministic asymptotic approach to 1.0 over ~10,000 blocks: 1 - exp(-age/10000)
	ageDec := sdkmath.LegacyNewDec(blocks)
	tenThousand := sdkmath.LegacyNewDec(10000)
	negRatio := ageDec.Neg().Quo(tenThousand)
	return sdkmath.LegacyOneDec().Sub(mathutil.ExpApprox(negRatio))
}

// ---- EndBlocker ----

// EndBlocker runs at the end of each block to update validator performance.
// Only validators who actually signed the previous block (BlockIDFlagCommit)
// receive uptime credit — preventing inflated reputation for offline validators.
func (k Keeper) EndBlocker(ctx sdk.Context) error {
	if k.scoringV2Enabled(ctx) {
		return k.endBlockerV2(ctx)
	}

	// Get the current block's proposer
	proposer := ctx.BlockHeader().ProposerAddress
	if proposer == nil {
		return nil
	}

	proposerAddr := sdk.ConsAddress(proposer).String()

	// Build a set of validators that actually signed the last block.
	// Only those with BlockIDFlagCommit are credited with uptime.
	signers := make(map[string]struct{})
	cometInfo := ctx.CometInfo()
	lastCommit := cometInfo.GetLastCommit()
	for i := 0; i < lastCommit.Votes().Len(); i++ {
		vote := lastCommit.Votes().Get(i)
		if vote.GetBlockIDFlag() == comet.BlockIDFlagCommit {
			addr := sdk.ConsAddress(vote.Validator().Address()).String()
			signers[addr] = struct{}{}
		}
	}

	// Read params once for the entire batch instead of per-validator.
	params := k.GetParams(ctx)

	// Ensure every signing validator has a reputation record.
	// Newly-joined validators get JoinedAtHeight set to the current block.
	// Sort addresses for deterministic iteration order.
	signerAddrs := make([]string, 0, len(signers))
	for addr := range signers {
		signerAddrs = append(signerAddrs, addr)
	}
	sort.Strings(signerAddrs)
	for _, addr := range signerAddrs {
		if _, found := k.GetValidatorReputation(ctx, addr); !found {
			k.SetValidatorReputation(ctx, types.ValidatorReputation{
				Address:        addr,
				JoinedAtHeight: ctx.BlockHeight(),
				CompositeScore: params.ParamMinScore().String(),
			})
		}
	}

	// Update all validator reputations
	reps := k.GetAllValidatorReputations(ctx)
	for _, rep := range reps {
		// Only credit uptime to validators who actually signed the block.
		if _, signed := signers[rep.Address]; signed {
			rep.UptimeBlocks++
		} else if len(signers) > 0 {
			// If we have signer info and this validator did not sign, count as missed.
			rep.MissedBlocks++
		}

		// If this validator was the proposer, increment proposed blocks
		if rep.Address == proposerAddr {
			rep.ProposedBlocks++
		}

		// Recalculate composite score using the already-loaded rep (no double read).
		rep = k.calculateReputationFromExisting(ctx, rep, params)

		k.SetValidatorReputation(ctx, rep)

		// Record historical score for this block.
		k.RecordHistoricalScore(ctx, rep.Address, rep.CompositeScore)
	}

	return nil
}

// ---- Historical Scores ----

// RecordHistoricalScore persists a validator's composite score at the current
// block height. The key uses zero-padded height for correct lexicographic ordering.
// Old entries beyond maxHistoricalBlocks are pruned to prevent unbounded growth.
func (k Keeper) RecordHistoricalScore(ctx sdk.Context, valAddr string, score string) {
	key := append([]byte{}, types.HistoryPrefix...)
	key = append(key, []byte(fmt.Sprintf("%s/%020d", valAddr, ctx.BlockHeight()))...)
	hs := types.HistoricalScore{
		Height:    ctx.BlockHeight(),
		Score:     score,
		Timestamp: ctx.BlockTime(),
	}
	bz, err := json.Marshal(hs)
	if err != nil {
		k.logger.Error("failed to marshal historical score", "validator", valAddr, "error", err)
		return
	}
	store := ctx.KVStore(k.storeKey)
	store.Set(key, bz)

	// Prune entries older than maxHistoricalBlocks
	cutoff := ctx.BlockHeight() - maxHistoricalBlocks
	if cutoff <= 0 {
		return
	}
	prefix := append([]byte{}, types.HistoryPrefix...)
	prefix = append(prefix, []byte(valAddr+"/")...)
	cutoffKey := append([]byte{}, types.HistoryPrefix...)
	cutoffKey = append(cutoffKey, []byte(fmt.Sprintf("%s/%020d", valAddr, cutoff))...)

	iter := store.Iterator(prefix, cutoffKey)
	defer iter.Close()

	for ; iter.Valid(); iter.Next() {
		store.Delete(iter.Key())
	}
}

// ---- Genesis ----

func (k Keeper) InitGenesis(ctx sdk.Context, gs types.GenesisState) {
	if err := k.SetParams(ctx, gs.Params); err != nil {
		panic(fmt.Sprintf("failed to set reputation params: %v", err))
	}
	for _, val := range gs.Validators {
		// Ensure JoinedAtHeight is set for genesis validators
		if val.JoinedAtHeight == 0 {
			val.JoinedAtHeight = ctx.BlockHeight()
		}
		k.SetValidatorReputation(ctx, val)
	}
	k.importGovParticipation(ctx, gs.GovParticipation, gs.GovVotes)
}

func (k Keeper) ExportGenesis(ctx sdk.Context) *types.GenesisState {
	return &types.GenesisState{
		Params:           k.GetParams(ctx),
		Validators:       k.GetAllValidatorReputations(ctx),
		GovParticipation: k.exportGovParticipation(ctx),
		GovVotes:         k.exportGovVotes(ctx),
	}
}
