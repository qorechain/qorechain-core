package types

import (
	"fmt"
	"time"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// GenesisState is the stakingtier module's genesis state.
//
// The genuine genesis of a network that takes this module through the v3.2.4
// upgrade has no "stakingtier" entry at all, so InitGenesis does not run for
// it at height 0 and nothing is written; the upgrade handler initialises the
// module at the plan height instead.
type GenesisState struct {
	Params     Params      `json:"params"`
	Pool       Pool        `json:"pool"`
	NextLockID uint64      `json:"next_lock_id"`
	Locks      []Lock      `json:"locks"`
	Claimable  []Claimable `json:"claimable"`
	// SettleRound and SettlePending carry a settlement that was running over
	// several blocks at export (stakingtier-settle-work-bound). Both are
	// absent otherwise, so an export without one is unchanged.
	SettleRound   *SettleRound    `json:"settle_round,omitempty"`
	SettlePending []SettlePending `json:"settle_pending,omitempty"`
}

// DefaultGenesisState returns the default genesis state.
func DefaultGenesisState() *GenesisState {
	return &GenesisState{
		Params:     DefaultParams(),
		Pool:       DefaultPool(),
		NextLockID: 1,
		Locks:      []Lock{},
		Claimable:  []Claimable{},
	}
}

// Validate checks the genesis state, including that the pool's outstanding
// amount is exactly what the locks and claimable entries are owed.
func (gs GenesisState) Validate() error {
	if err := gs.Params.Validate(); err != nil {
		return fmt.Errorf("invalid params: %w", err)
	}
	if err := gs.Pool.Validate(); err != nil {
		return fmt.Errorf("invalid pool: %w", err)
	}
	if gs.NextLockID == 0 {
		return fmt.Errorf("next_lock_id must be at least 1")
	}
	owed := math.ZeroInt()
	seen := map[uint64]bool{}
	open := map[string]int{}
	var openCount uint64
	for i, l := range gs.Locks {
		if err := l.Validate(); err != nil {
			return fmt.Errorf("locks[%d]: %w", i, err)
		}
		if seen[l.ID] {
			return fmt.Errorf("locks[%d]: duplicate id %d", i, l.ID)
		}
		seen[l.ID] = true
		// A lock ends its term's calendar
		// months after it started (LockDelegation sets both from the same block
		// time, and nothing changes either afterwards). Before
		// stakingtier-lockend-clamped the end is LockEnd (which can roll into
		// the following month), from it LockEndClamped; an export carries
		// locks of both kinds, so either is accepted. The tier bonus is not
		// checked against the current tier table: it is the bonus of the table
		// in force when the lock was made, which governance may change since.
		if !LockEndAccepted(l.StartTime, l.Months, l.EndTime) {
			return fmt.Errorf("locks[%d]: end_time %d is not %d months after start_time %d (want %d or %d)", i, l.EndTime, l.Months, l.StartTime,
				LockEnd(time.Unix(l.StartTime, 0), l.Months).Unix(), LockEndClamped(time.Unix(l.StartTime, 0), l.Months).Unix())
		}
		if l.ID >= gs.NextLockID {
			return fmt.Errorf("locks[%d]: id %d is not below next_lock_id %d", i, l.ID, gs.NextLockID)
		}
		if _, err := sdk.AccAddressFromBech32(l.Delegator); err != nil {
			return fmt.Errorf("locks[%d]: invalid delegator: %w", i, err)
		}
		if _, err := sdk.ValAddressFromBech32(l.Validator); err != nil {
			return fmt.Errorf("locks[%d]: invalid validator: %w", i, err)
		}
		if !l.Released {
			open[l.Delegator]++
			openCount++
			if open[l.Delegator] > MaxLocksPerDelegator {
				return fmt.Errorf("locks[%d]: delegator %s holds more than %d open locks", i, l.Delegator, MaxLocksPerDelegator)
			}
		}
		owed = owed.Add(l.Normalized().Accrued)
	}
	claimants := map[string]bool{}
	for i, c := range gs.Claimable {
		if _, err := sdk.AccAddressFromBech32(c.Address); err != nil {
			return fmt.Errorf("claimable[%d]: invalid address: %w", i, err)
		}
		if claimants[c.Address] {
			return fmt.Errorf("claimable[%d]: duplicate address %s", i, c.Address)
		}
		claimants[c.Address] = true
		if c.Amount.IsNil() || !c.Amount.IsPositive() {
			return fmt.Errorf("claimable[%d]: amount must be positive", i)
		}
		owed = owed.Add(c.Amount)
	}
	pool := gs.Pool.Normalized()
	if !pool.Outstanding.Equal(owed) {
		return fmt.Errorf("pool outstanding %s does not equal what locks and claimable entries are owed, %s",
			pool.Outstanding, owed)
	}
	if pool.LockCount != openCount {
		return fmt.Errorf("pool lock_count %d does not equal the %d open locks", pool.LockCount, openCount)
	}
	return gs.validateSettleRound()
}

// validateSettleRound checks a settlement carried over several blocks: no
// pending entry without a round, each entry once, and never more pending than
// the round found owed (exactly that much while it is still computing it).
func (gs GenesisState) validateSettleRound() error {
	if gs.SettleRound == nil {
		if len(gs.SettlePending) > 0 {
			return fmt.Errorf("settle_pending without a settle_round")
		}
		return nil
	}
	r := gs.SettleRound.Normalized()
	if err := r.Validate(); err != nil {
		return err
	}
	pending := math.ZeroInt()
	seenLock := map[uint64]bool{}
	seenOp := map[string]bool{}
	for i, p := range gs.SettlePending {
		if err := p.Validate(); err != nil {
			return fmt.Errorf("settle_pending[%d]: %w", i, err)
		}
		if p.LockID != 0 {
			if seenLock[p.LockID] {
				return fmt.Errorf("settle_pending[%d]: duplicate lock %d", i, p.LockID)
			}
			seenLock[p.LockID] = true
		} else {
			if seenOp[p.Operator] {
				return fmt.Errorf("settle_pending[%d]: duplicate operator %s", i, p.Operator)
			}
			seenOp[p.Operator] = true
		}
		pending = pending.Add(p.Owed)
	}
	if pending.GT(r.TotalOwed) || (r.Phase == SettlePhaseOwed && !pending.Equal(r.TotalOwed)) {
		return fmt.Errorf("settle_pending owes %s against the round's %s (phase %d)", pending, r.TotalOwed, r.Phase)
	}
	return nil
}
