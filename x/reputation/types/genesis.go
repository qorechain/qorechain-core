package types

import (
	"fmt"
	"strings"

	sdkmath "cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// GenesisState defines the reputation module's genesis state.
type GenesisState struct {
	Params     ReputationParams      `json:"params"`
	Validators []ValidatorReputation `json:"validators"`
	// GovParticipation is every validator's governance participation window
	// (scoring v2) and GovVotes the vote marks of proposals still in their
	// voting period (an export used to drop both). Omitted
	// while empty, so a genesis written before they existed reads and
	// writes unchanged.
	GovParticipation []GovParticipationWindow `json:"gov_participation,omitempty"`
	GovVotes         []GovVoteMark            `json:"gov_votes,omitempty"`
}

// GovParticipationWindow is one validator's participation window: one
// character per eligible proposal, oldest first, '1' voted and '0' did not, at
// most GovParticipationWindowLen of them.
type GovParticipationWindow struct {
	Validator string `json:"validator"` // operator (valoper) address
	Marks     string `json:"marks"`
}

// GovVoteMark records that a validator operator voted on a proposal whose
// voting period has not ended.
type GovVoteMark struct {
	ProposalID uint64 `json:"proposal_id"`
	Validator  string `json:"validator"` // operator (valoper) address
}

// GovParticipationWindowLen is how many proposals a participation window
// holds (keeper.GovParticipationWindow).
const GovParticipationWindowLen = 10

// DefaultGenesisState returns the default genesis state.
func DefaultGenesisState() *GenesisState {
	return &GenesisState{
		Params:     DefaultReputationParams(),
		Validators: []ValidatorReputation{},
	}
}

// Validate performs basic genesis state validation.
func (gs GenesisState) Validate() error {
	if err := gs.Params.Validate(); err != nil {
		return err
	}
	seen := make(map[string]bool, len(gs.GovParticipation))
	for _, w := range gs.GovParticipation {
		val, err := sdk.ValAddressFromBech32(w.Validator)
		if err != nil {
			return ErrInvalidParams.Wrapf("gov_participation: validator %q: %s", w.Validator, err)
		}
		// Duplicates by address bytes: bech32 also accepts the upper-case form.
		if seen[string(val)] {
			return ErrInvalidParams.Wrapf("gov_participation: validator %s listed twice", w.Validator)
		}
		seen[string(val)] = true
		if len(w.Marks) == 0 || len(w.Marks) > GovParticipationWindowLen ||
			strings.Trim(w.Marks, "01") != "" {
			return ErrInvalidParams.Wrapf("gov_participation: validator %s: marks %q must be 1 to %d characters of 0 and 1",
				w.Validator, w.Marks, GovParticipationWindowLen)
		}
	}
	votes := make(map[string]bool, len(gs.GovVotes))
	for _, v := range gs.GovVotes {
		val, err := sdk.ValAddressFromBech32(v.Validator)
		if err != nil {
			return ErrInvalidParams.Wrapf("gov_votes: validator %q: %s", v.Validator, err)
		}
		key := fmt.Sprintf("%d/%x", v.ProposalID, []byte(val))
		if votes[key] {
			return ErrInvalidParams.Wrapf("gov_votes: proposal %d validator %s listed twice", v.ProposalID, v.Validator)
		}
		votes[key] = true
	}
	return nil
}

// Validate checks the parameter set: the four weights sum to 1 (within 0.01)
// and the decay constant is positive. A zero lambda would divide by zero in the
// time decay. It is the rule genesis validation has always applied, now also
// applied by Keeper.SetParams so no path can store what genesis would refuse.
func (p ReputationParams) Validate() error {
	alpha := p.ParamAlpha()
	beta := p.ParamBeta()
	gamma := p.ParamGamma()
	delta := p.ParamDelta()
	lambda := p.ParamLambda()

	sum := alpha.Add(beta).Add(gamma).Add(delta)
	lower := sdkmath.LegacyNewDecWithPrec(99, 2)  // 0.99
	upper := sdkmath.LegacyNewDecWithPrec(101, 2) // 1.01
	if sum.LT(lower) || sum.GT(upper) {
		return ErrInvalidParams.Wrapf("weights must sum to 1.0, got %s", sum.String())
	}
	if !lambda.IsPositive() {
		return ErrInvalidParams.Wrap("lambda must be positive")
	}
	return nil
}
