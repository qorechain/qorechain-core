package types

import (
	"fmt"

	"cosmossdk.io/math"
)

// GenesisState defines the burn module's genesis state.
type GenesisState struct {
	Params         Params         `json:"params"`
	Stats          BurnStats      `json:"stats"`
	Records        []BurnRecord   `json:"records"`
	MilestoneState MilestoneState `json:"milestone_state"`
	// StrandedRewards is the governance-releasable stranded staker share
	// recorded by the v3.2.0 release handler. Absent on a
	// chain that never took the snapshot; files without the field import as
	// before.
	StrandedRewards *StrandedRewards `json:"stranded_rewards,omitempty"`
}

// DefaultGenesisState returns the default genesis state.
func DefaultGenesisState() *GenesisState {
	return &GenesisState{
		Params:         DefaultParams(),
		Stats:          DefaultBurnStats(),
		Records:        []BurnRecord{},
		MilestoneState: DefaultMilestoneState(),
	}
}

// Validate performs basic validation of the genesis state.
func (gs GenesisState) Validate() error {
	if err := gs.Params.Validate(); err != nil {
		return fmt.Errorf("invalid params: %w", err)
	}
	if gs.Stats.TotalBurned.IsNil() || gs.Stats.TotalBurned.IsNegative() {
		return fmt.Errorf("total_burned must be non-negative")
	}
	recorded := math.ZeroInt()
	for i, r := range gs.Records {
		if !IsValidBurnSource(r.Source) {
			return fmt.Errorf("record[%d]: invalid source %q", i, r.Source)
		}
		if r.Amount.IsNil() || r.Amount.IsNegative() {
			return fmt.Errorf("record[%d]: amount must be non-negative", i)
		}
		recorded = recorded.Add(r.Amount)
	}
	// Every burn adds its amount to total_burned and writes one record;
	// records past the retention window are pruned, totals never are. So
	// the records kept can add up to less than the total, never to more.
	if recorded.GT(gs.Stats.TotalBurned) {
		return fmt.Errorf("records add up to %s, above total_burned %s", recorded, gs.Stats.TotalBurned)
	}
	// Every burn adds the same amount to total_burned and to its source's
	// figure, so the per-source figures add up to the total exactly.
	if len(gs.Stats.BurnsBySource) > 0 {
		bySource := math.ZeroInt()
		for src, amt := range gs.Stats.BurnsBySource {
			if amt.IsNil() || amt.IsNegative() {
				return fmt.Errorf("burns_by_source[%s] must be non-negative", src)
			}
			bySource = bySource.Add(amt)
		}
		if !bySource.Equal(gs.Stats.TotalBurned) {
			return fmt.Errorf("burns_by_source add up to %s, total_burned is %s", bySource, gs.Stats.TotalBurned)
		}
	}
	// The milestone schedule is walked from the tier after the last one
	// triggered: -1 (none yet) up to the last tier. An index below -1 would
	// index the schedule out of range at the next block.
	if idx := gs.MilestoneState.LastTriggeredIndex; idx < -1 || idx >= len(gs.Params.MilestoneBurnSchedule) && idx != -1 {
		return fmt.Errorf("milestone_state.last_triggered_index %d outside -1..%d", idx, len(gs.Params.MilestoneBurnSchedule)-1)
	}
	if gs.StrandedRewards != nil {
		if err := gs.StrandedRewards.Validate(); err != nil {
			return fmt.Errorf("invalid stranded_rewards: %w", err)
		}
		if gs.StrandedRewards.SnapshotHeight < 0 {
			return fmt.Errorf("invalid stranded_rewards: snapshot_height must be non-negative")
		}
	}
	return nil
}
