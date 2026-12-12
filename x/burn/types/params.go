package types

import (
	"fmt"

	"cosmossdk.io/math"
)

// Params defines the configurable parameters for the burn module.
type Params struct {
	GasBurnRate           math.LegacyDec      `json:"gas_burn_rate"`           // 0.30 — 30% of fees burned
	ContractCreateFee     math.Int            `json:"contract_create_fee"`     // flat QOR fee for contract creation
	AIServiceBurnRate     math.LegacyDec      `json:"ai_service_burn_rate"`    // 0.50 — 50% of AI service fees
	BridgeBurnRate        math.LegacyDec      `json:"bridge_burn_rate"`        // 1.00 — 100% of bridge fees
	FailedTxBurnRate      math.LegacyDec      `json:"failed_tx_burn_rate"`     // partial gas burn on failure
	ValidatorShare        math.LegacyDec      `json:"validator_share"`         // 0.37 — 37% to validators
	TreasuryShare         math.LegacyDec      `json:"treasury_share"`          // 0.20 — 20% to treasury
	StakerShare           math.LegacyDec      `json:"staker_share"`            // 0.10 — 10% to stakers
	LightNodeShare        math.LegacyDec      `json:"light_node_share"`        // 0.03 — 3% to light nodes
	MilestoneBurnSchedule []MilestoneBurnTier `json:"milestone_burn_schedule"` // TX count milestone burns
	Enabled               bool                `json:"enabled"`
}

// DefaultParams returns the default burn module parameters.
// Fee distribution per QCTokenomics v2: 37% validators, 30% burn, 20% treasury, 10% stakers, 3% light nodes.
func DefaultParams() Params {
	return Params{
		GasBurnRate:       math.LegacyNewDecWithPrec(30, 2), // 0.30 — 30% burned
		ContractCreateFee: math.NewInt(100_000_000),         // 100 QOR in uqor
		AIServiceBurnRate: math.LegacyNewDecWithPrec(50, 2), // 0.50
		BridgeBurnRate:    math.LegacyOneDec(),              // 1.00
		FailedTxBurnRate:  math.LegacyNewDecWithPrec(10, 2), // 0.10
		ValidatorShare:    math.LegacyNewDecWithPrec(37, 2), // 0.37 — 37%
		TreasuryShare:     math.LegacyNewDecWithPrec(20, 2), // 0.20 — 20%
		StakerShare:       math.LegacyNewDecWithPrec(10, 2), // 0.10 — 10%
		LightNodeShare:    math.LegacyNewDecWithPrec(3, 2),  // 0.03 — 3%
		MilestoneBurnSchedule: []MilestoneBurnTier{
			{TxThreshold: 1_000_000, BurnAmount: math.NewInt(1_000_000_000_000)},   // 1M TX → burn 1M QOR
			{TxThreshold: 10_000_000, BurnAmount: math.NewInt(10_000_000_000_000)}, // 10M TX → burn 10M QOR
		},
		Enabled: true,
	}
}

// Validate checks param correctness.
func (p Params) Validate() error {
	// A field missing from a genesis file or an upgrade's JSON decodes as a
	// nil value, on which IsNegative panics; refuse it as an error instead.
	for _, d := range []struct {
		name string
		v    math.LegacyDec
	}{
		{"gas_burn_rate", p.GasBurnRate},
		{"ai_service_burn_rate", p.AIServiceBurnRate},
		{"bridge_burn_rate", p.BridgeBurnRate},
		{"failed_tx_burn_rate", p.FailedTxBurnRate},
	} {
		if d.v.IsNil() {
			return fmt.Errorf("%s must be set", d.name)
		}
	}
	if p.ContractCreateFee.IsNil() {
		return fmt.Errorf("contract_create_fee must be set")
	}
	if p.GasBurnRate.IsNegative() || p.GasBurnRate.GT(math.LegacyOneDec()) {
		return fmt.Errorf("gas_burn_rate must be between 0 and 1, got %s", p.GasBurnRate)
	}
	if p.ContractCreateFee.IsNegative() {
		return fmt.Errorf("contract_create_fee must be non-negative")
	}
	if p.AIServiceBurnRate.IsNegative() || p.AIServiceBurnRate.GT(math.LegacyOneDec()) {
		return fmt.Errorf("ai_service_burn_rate must be between 0 and 1")
	}
	if p.BridgeBurnRate.IsNegative() || p.BridgeBurnRate.GT(math.LegacyOneDec()) {
		return fmt.Errorf("bridge_burn_rate must be between 0 and 1")
	}
	if p.FailedTxBurnRate.IsNegative() || p.FailedTxBurnRate.GT(math.LegacyOneDec()) {
		return fmt.Errorf("failed_tx_burn_rate must be between 0 and 1")
	}
	// Each share is bounded on its own, not only through the sum: 1.3 and -0.3
	// also add up, and a negative share would reach the distribution split.
	for _, s := range []struct {
		name string
		v    math.LegacyDec
	}{
		{"validator_share", p.ValidatorShare},
		{"treasury_share", p.TreasuryShare},
		{"staker_share", p.StakerShare},
		{"light_node_share", p.LightNodeShare},
	} {
		if s.v.IsNil() || s.v.IsNegative() || s.v.GT(math.LegacyOneDec()) {
			return fmt.Errorf("%s must be between 0 and 1, got %s", s.name, s.v)
		}
	}
	// validator_share + burn (gas_burn_rate) + treasury + staker + light_node must equal 1.0
	totalShares := p.ValidatorShare.Add(p.GasBurnRate).Add(p.TreasuryShare).Add(p.StakerShare).Add(p.LightNodeShare)
	if !totalShares.Equal(math.LegacyOneDec()) {
		return fmt.Errorf("fee shares must sum to 1.0, got %s", totalShares)
	}
	// Validate milestone burn schedule: thresholds must be strictly increasing, amounts positive
	for i, tier := range p.MilestoneBurnSchedule {
		if tier.TxThreshold == 0 {
			return fmt.Errorf("milestone_burn_schedule[%d]: tx_threshold must be > 0", i)
		}
		if tier.BurnAmount.IsNil() || !tier.BurnAmount.IsPositive() {
			return fmt.Errorf("milestone_burn_schedule[%d]: burn_amount must be positive", i)
		}
		if i > 0 && tier.TxThreshold <= p.MilestoneBurnSchedule[i-1].TxThreshold {
			return fmt.Errorf("milestone_burn_schedule[%d]: tx_threshold must be strictly increasing", i)
		}
	}
	return nil
}
