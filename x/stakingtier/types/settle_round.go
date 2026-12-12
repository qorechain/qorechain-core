package types

import (
	"fmt"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// Settlement phases of a round that runs over several blocks.
const (
	// SettlePhaseOwed computes what every lock is owed, a bounded number of
	// locks per block, walking the delegator index.
	SettlePhaseOwed uint32 = 1
	// SettlePhaseCredit credits what was funded, a bounded number of entries
	// per block.
	SettlePhaseCredit uint32 = 2
)

// ValidatorPart is the validator bonus rate of one validator in a round: the
// part of the ceiling the operator's own locks leave to it.
type ValidatorPart struct {
	Validator string         `json:"validator"`
	Rate      math.LegacyDec `json:"rate"`
}

// SettleRound is an epoch settlement that did not fit one block's work bound
// (stakingtier-settle-work-bound). It settles the period [From, Now] exactly
// as a single-block settlement does, in two passes: what is owed (phase 1),
// then, once the whole amount is known and funded, the credits (phase 2).
type SettleRound struct {
	Phase       uint32          `json:"phase"`
	From        int64           `json:"from"`
	Now         int64           `json:"now"`
	Period      int64           `json:"period"`
	StartHeight int64           `json:"start_height"`
	Enabled     bool            `json:"enabled"`
	Base        math.LegacyDec  `json:"base"`
	Validators  []ValidatorPart `json:"validators,omitempty"`
	// Cursor is the delegator index key phase 1 resumes from.
	Cursor    []byte   `json:"cursor,omitempty"`
	TotalOwed math.Int `json:"total_owed"`
	Funded    math.Int `json:"funded"`
	ToMint    math.Int `json:"to_mint"`
}

// Normalized returns the round with nil amounts read as zero.
func (r SettleRound) Normalized() SettleRound {
	r.TotalOwed, r.Funded, r.ToMint = zeroIfNil(r.TotalOwed), zeroIfNil(r.Funded), zeroIfNil(r.ToMint)
	if r.Base.IsNil() {
		r.Base = math.LegacyZeroDec()
	}
	return r
}

// Validate checks a round's own fields.
func (r SettleRound) Validate() error {
	r = r.Normalized()
	if r.Phase != SettlePhaseOwed && r.Phase != SettlePhaseCredit {
		return fmt.Errorf("settle round phase must be %d or %d, got %d", SettlePhaseOwed, SettlePhaseCredit, r.Phase)
	}
	if r.Now <= 0 || r.From <= 0 || r.From > r.Now || r.Period != r.Now-r.From {
		return fmt.Errorf("settle round period [%d, %d] (%d s) is inconsistent", r.From, r.Now, r.Period)
	}
	if r.TotalOwed.IsNegative() || r.Funded.IsNegative() || r.ToMint.IsNegative() || r.Base.IsNegative() {
		return fmt.Errorf("settle round amounts must be non-negative")
	}
	if r.Funded.GT(r.TotalOwed) || r.ToMint.GT(r.Funded) {
		return fmt.Errorf("settle round funded %s / minted %s exceed what is owed %s", r.Funded, r.ToMint, r.TotalOwed)
	}
	if r.Phase == SettlePhaseOwed && (r.Funded.IsPositive() || r.ToMint.IsPositive()) {
		return fmt.Errorf("settle round is funded before its owed pass ended")
	}
	for i, v := range r.Validators {
		if _, err := sdk.ValAddressFromBech32(v.Validator); err != nil {
			return fmt.Errorf("settle round validators[%d]: %w", i, err)
		}
		if v.Rate.IsNil() || v.Rate.IsNegative() {
			return fmt.Errorf("settle round validators[%d]: rate must be non-negative", i)
		}
	}
	return nil
}

// SettlePending is what one lock (LockID) or one validator operator's
// self-bond (Operator) is owed in the running round.
type SettlePending struct {
	LockID   uint64   `json:"lock_id,omitempty"`
	Operator string   `json:"operator,omitempty"`
	Owed     math.Int `json:"owed"`
}

// Validate checks an entry's own fields.
func (p SettlePending) Validate() error {
	if (p.LockID == 0) == (p.Operator == "") {
		return fmt.Errorf("settle pending entry must name exactly one of lock_id and operator")
	}
	if p.Operator != "" {
		if _, err := sdk.AccAddressFromBech32(p.Operator); err != nil {
			return fmt.Errorf("settle pending operator: %w", err)
		}
	}
	if p.Owed.IsNil() || p.Owed.IsNegative() {
		return fmt.Errorf("settle pending owed must be non-negative")
	}
	return nil
}
