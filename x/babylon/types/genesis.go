package types

import (
	"fmt"

	"github.com/cosmos/cosmos-sdk/types/bech32"
)

// GenesisState defines the babylon module genesis state.
type GenesisState struct {
	Config    BTCRestakingConfig   `json:"config"`
	Positions []BTCStakingPosition `json:"positions"`
}

// DefaultGenesisState returns the default genesis state.
func DefaultGenesisState() *GenesisState {
	return &GenesisState{
		Config:    DefaultBTCRestakingConfig(),
		Positions: []BTCStakingPosition{},
	}
}

// Validate validates the genesis state.
func (gs GenesisState) Validate() error {
	if gs.Config.MinStakeAmount <= 0 {
		return fmt.Errorf("min stake amount must be positive")
	}
	if gs.Config.UnbondingPeriod <= 0 {
		return fmt.Errorf("unbonding period must be positive")
	}
	if gs.Config.CheckpointInterval <= 0 {
		return fmt.Errorf("checkpoint interval must be positive")
	}
	// Positions are stored under their ID, so a duplicate would silently
	// overwrite another; each must also be a position the module could have
	// written.
	seen := make(map[string]struct{}, len(gs.Positions))
	for i, p := range gs.Positions {
		if p.ID == "" {
			return fmt.Errorf("positions[%d]: empty id", i)
		}
		if _, dup := seen[p.ID]; dup {
			return fmt.Errorf("positions[%d]: duplicate id %q", i, p.ID)
		}
		seen[p.ID] = struct{}{}
		if _, _, err := bech32.DecodeAndConvert(p.StakerAddress); err != nil {
			return fmt.Errorf("positions[%d]: staker address %q: %w", i, p.StakerAddress, err)
		}
		if p.AmountSatoshis <= 0 {
			return fmt.Errorf("positions[%d]: amount_satoshis must be positive, got %d", i, p.AmountSatoshis)
		}
		if p.UnbondingHeight < 0 {
			return fmt.Errorf("positions[%d]: unbonding_height must be non-negative, got %d", i, p.UnbondingHeight)
		}
		switch p.Status {
		case PositionStatusActive, PositionStatusUnbonding, PositionStatusWithdrawn:
		default:
			return fmt.Errorf("positions[%d]: invalid status %q", i, p.Status)
		}
	}
	return nil
}

// Position statuses (BTCStakingPosition.Status).
const (
	PositionStatusActive    = "active"
	PositionStatusUnbonding = "unbonding"
	PositionStatusWithdrawn = "withdrawn"
)
