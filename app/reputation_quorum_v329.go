package app

import (
	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"

	pqctypes "github.com/qorechain/qorechain-core/x/pqc/types"
)

// proposalReachedQuorum reports whether a proposal whose voting period has
// just ended reached quorum (reputation-gov-participation-quorum). x/gov stores the final tally before it runs
// AfterProposalVotingPeriodEnded, in the same block, so this reads what the
// tally decided on: a passed proposal reached quorum; otherwise the counted
// power of the stored tally (yes, abstain, no and veto) is compared with the
// bonded total and the quorum parameter exactly as x/gov's Tally does. The
// stored counts are the tally's sums truncated to integers, which can only
// under-count by less than one uqor per option.
func (app *QoreChainApp) proposalReachedQuorum(ctx sdk.Context, proposalID uint64) bool {
	// From reputation-quorum-from-gov-tally: x/gov's own decision of the
	// tally that just ended, which the full build's end blocker puts on the
	// hook context (GovQuorumDecision). It is what x/gov decided, whatever
	// tally function ran, so the window can never disagree with it.
	if GovQuorumDecision != nil && app.PQCKeeper.ProtocolFeatureEnabled(ctx, pqctypes.FeatureReputationQuorumFromGovTally) {
		if reached, known := GovQuorumDecision(ctx); known {
			return reached
		}
	}
	p, err := app.GovKeeper.Proposals.Get(ctx, proposalID)
	if err != nil {
		return false
	}
	if p.Status == govv1.StatusPassed {
		return true
	}
	if p.FinalTallyResult == nil {
		return false
	}
	totalBonded, err := app.StakingKeeper.TotalBondedTokens(ctx)
	if err != nil {
		return false
	}
	params, err := app.GovKeeper.Params.Get(ctx)
	if err != nil {
		return false
	}
	quorum, err := math.LegacyNewDecFromStr(params.Quorum)
	if err != nil {
		return false
	}
	return tallyReachedQuorum(*p.FinalTallyResult, totalBonded, quorum)
}

// GovQuorumDecision reads, from the context of the
// AfterProposalVotingPeriodEnded hook, whether the tally that just ended
// reached quorum, as x/gov decided it. Wired by the full build, whose patched
// x/gov end blocker carries the decision; nil (the recomputation below) in a
// build without it.
var GovQuorumDecision func(ctx sdk.Context) (reached, known bool)

// tallyReachedQuorum is x/gov's quorum rule on a stored tally: the counted
// power over the bonded total is not below quorum. No bonded stake, or a
// tally that does not decode, is no quorum.
func tallyReachedQuorum(t govv1.TallyResult, totalBonded math.Int, quorum math.LegacyDec) bool {
	if totalBonded.IsNil() || !totalBonded.IsPositive() {
		return false
	}
	counted := math.ZeroInt()
	for _, s := range []string{t.YesCount, t.AbstainCount, t.NoCount, t.NoWithVetoCount} {
		if s == "" {
			continue
		}
		n, ok := math.NewIntFromString(s)
		if !ok || n.IsNegative() {
			return false
		}
		counted = counted.Add(n)
	}
	return !math.LegacyNewDecFromInt(counted).Quo(math.LegacyNewDecFromInt(totalBonded)).LT(quorum)
}
