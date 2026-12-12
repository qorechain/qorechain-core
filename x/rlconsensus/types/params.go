package types

import (
	"fmt"

	"cosmossdk.io/math"
)

// AgentMode represents the operating mode of the RL agent.
type AgentMode uint8

const (
	// AgentModeShadow logs recommendations without applying them.
	AgentModeShadow AgentMode = 0
	// AgentModeConservative applies changes within tight bounds.
	AgentModeConservative AgentMode = 1
	// AgentModeAutonomous applies changes within wider bounds.
	AgentModeAutonomous AgentMode = 2
	// AgentModePaused disables observation and action entirely.
	AgentModePaused AgentMode = 3
)

// String returns the human-readable name of an AgentMode.
func (m AgentMode) String() string {
	switch m {
	case AgentModeShadow:
		return "shadow"
	case AgentModeConservative:
		return "conservative"
	case AgentModeAutonomous:
		return "autonomous"
	case AgentModePaused:
		return "paused"
	default:
		return fmt.Sprintf("unknown(%d)", m)
	}
}

// ValidAgentMode returns true if the mode is a recognized value.
func ValidAgentMode(m AgentMode) bool {
	return m <= AgentModePaused
}

// Default parameter values.
const (
	DefaultEnabled              = true
	DefaultObservationInterval  = uint64(10)
	DefaultBlockTimeMs          = int64(5000)
	DefaultValidatorSetSize     = uint64(100)
	DefaultCircuitBreakerWindow = uint64(50)
)

// Default string representations for LegacyDec fields.
const (
	DefaultMaxChangeConservative        = "0.10"
	DefaultMaxChangeAutonomous          = "0.25"
	DefaultCircuitBreakerThreshold      = "0.50"
	DefaultBaseGasPrice                 = "100"
	DefaultRewardWeightThroughput       = "0.30"
	DefaultRewardWeightFinality         = "0.25"
	DefaultRewardWeightDecentralization = "0.20"
	DefaultRewardWeightMEV              = "0.15"
	DefaultRewardWeightFailedTxs        = "0.10"
)

// RewardWeights defines the relative importance of each reward component.
// All weights must sum to exactly 1.0.
type RewardWeights struct {
	Throughput       string `json:"throughput"`
	Finality         string `json:"finality"`
	Decentralization string `json:"decentralization"`
	MEV              string `json:"mev"`
	FailedTxs        string `json:"failed_txs"`
}

// DefaultRewardWeights returns the default reward weight configuration.
func DefaultRewardWeights() RewardWeights {
	return RewardWeights{
		Throughput:       DefaultRewardWeightThroughput,
		Finality:         DefaultRewardWeightFinality,
		Decentralization: DefaultRewardWeightDecentralization,
		MEV:              DefaultRewardWeightMEV,
		FailedTxs:        DefaultRewardWeightFailedTxs,
	}
}

// Validate checks that all reward weights are valid decimals and sum to 1.0.
func (rw RewardWeights) Validate() error {
	t, err := math.LegacyNewDecFromStr(rw.Throughput)
	if err != nil {
		return fmt.Errorf("invalid throughput weight: %w", err)
	}
	f, err := math.LegacyNewDecFromStr(rw.Finality)
	if err != nil {
		return fmt.Errorf("invalid finality weight: %w", err)
	}
	d, err := math.LegacyNewDecFromStr(rw.Decentralization)
	if err != nil {
		return fmt.Errorf("invalid decentralization weight: %w", err)
	}
	m, err := math.LegacyNewDecFromStr(rw.MEV)
	if err != nil {
		return fmt.Errorf("invalid MEV weight: %w", err)
	}
	ft, err := math.LegacyNewDecFromStr(rw.FailedTxs)
	if err != nil {
		return fmt.Errorf("invalid failed_txs weight: %w", err)
	}

	sum := t.Add(f).Add(d).Add(m).Add(ft)
	one := math.LegacyOneDec()
	if !sum.Equal(one) {
		return fmt.Errorf("reward weights must sum to 1.0, got %s", sum.String())
	}
	return nil
}

// ValidateBounds checks that every weight lies in [0, 1].
// Validate alone accepted weights such as mev=-1.0 with throughput=2.0, which
// still sum to 1. The governance handler applies it from
// FeatureRLParamBounds; Validate stays as it was, because it also guards
// historical messages replayed below that switch.
func (rw RewardWeights) ValidateBounds() error {
	if err := rw.Validate(); err != nil {
		return err
	}
	one := math.LegacyOneDec()
	for _, w := range []struct{ name, val string }{
		{"throughput", rw.Throughput},
		{"finality", rw.Finality},
		{"decentralization", rw.Decentralization},
		{"mev", rw.MEV},
		{"failed_txs", rw.FailedTxs},
	} {
		d, err := math.LegacyNewDecFromStr(w.val)
		if err != nil {
			return fmt.Errorf("invalid %s weight: %w", w.name, err)
		}
		if d.IsNegative() || d.GT(one) {
			return fmt.Errorf("%s weight must be between 0 and 1, got %s", w.name, d)
		}
	}
	return nil
}

// Params defines the configurable parameters for the RL consensus module.
type Params struct {
	Enabled                 bool          `json:"enabled"`
	ObservationInterval     uint64        `json:"observation_interval"`
	AgentMode               AgentMode     `json:"agent_mode"`
	MaxChangeConservative   string        `json:"max_change_conservative"`
	MaxChangeAutonomous     string        `json:"max_change_autonomous"`
	CircuitBreakerWindow    uint64        `json:"circuit_breaker_window"`
	CircuitBreakerThreshold string        `json:"circuit_breaker_threshold"`
	RewardWeights           RewardWeights `json:"reward_weights"`
	DefaultBlockTimeMs      int64         `json:"default_block_time_ms"`
	DefaultBaseGasPrice     string        `json:"default_base_gas_price"`
	DefaultValidatorSetSize uint64        `json:"default_validator_set_size"`

	// Gas floor band (FeatureRLApplyGasFloor), set by MsgUpdateGasFloorBand.
	// With GasFloorApplyEnabled false the agent's gas price floor stays in
	// this module. Omitted when empty, so params stored before the switch keep
	// their bytes.
	GasFloorApplyEnabled  bool   `json:"gas_floor_apply_enabled,omitempty"`
	GasFloorMin           string `json:"gas_floor_min,omitempty"`
	GasFloorMax           string `json:"gas_floor_max,omitempty"`
	GasFloorMaxStepChange string `json:"gas_floor_max_step_change,omitempty"`
}

// MaxGasFloorStepChange is the largest relative change of the x/feemarket
// minimum gas price one agent step may make, whatever the band says.
var MaxGasFloorStepChange = math.LegacyMustNewDecFromStr("0.5")

// GasFloorBand is the parsed gas floor band.
type GasFloorBand struct {
	Min, Max, MaxStep math.LegacyDec
}

// ValidateGasFloorBand checks a band: 0 < min <= max and 0 < max_step <= 0.5.
func ValidateGasFloorBand(minS, maxS, stepS string) (GasFloorBand, error) {
	minD, err := math.LegacyNewDecFromStr(minS)
	if err != nil {
		return GasFloorBand{}, fmt.Errorf("invalid gas floor min: %w", err)
	}
	maxD, err := math.LegacyNewDecFromStr(maxS)
	if err != nil {
		return GasFloorBand{}, fmt.Errorf("invalid gas floor max: %w", err)
	}
	step, err := math.LegacyNewDecFromStr(stepS)
	if err != nil {
		return GasFloorBand{}, fmt.Errorf("invalid gas floor max step change: %w", err)
	}
	if !minD.IsPositive() || maxD.LT(minD) {
		return GasFloorBand{}, fmt.Errorf("gas floor band must satisfy 0 < min <= max, got [%s, %s]", minD, maxD)
	}
	if !step.IsPositive() || step.GT(MaxGasFloorStepChange) {
		return GasFloorBand{}, fmt.Errorf("gas floor max step change must be in (0, %s], got %s", MaxGasFloorStepChange, step)
	}
	return GasFloorBand{Min: minD, Max: maxD, MaxStep: step}, nil
}

// GasFloorBandValue returns the band when applying is enabled and the band is
// valid.
func (p Params) GasFloorBandValue() (GasFloorBand, bool) {
	if !p.GasFloorApplyEnabled {
		return GasFloorBand{}, false
	}
	b, err := ValidateGasFloorBand(p.GasFloorMin, p.GasFloorMax, p.GasFloorMaxStepChange)
	return b, err == nil
}

// MaxObservationInterval and MaxDefaultValidatorSetSize bound the two
// genesis-only integer parameters: an observation every
// 100,000 blocks is already about a week apart, and no network runs more
// validators than this.
const (
	MaxObservationInterval     = uint64(100_000)
	MaxDefaultValidatorSetSize = uint64(10_000)
)

// DefaultParams returns a default set of RL consensus parameters.
func DefaultParams() Params {
	return Params{
		Enabled:                 DefaultEnabled,
		ObservationInterval:     DefaultObservationInterval,
		AgentMode:               AgentModeConservative,
		MaxChangeConservative:   DefaultMaxChangeConservative,
		MaxChangeAutonomous:     DefaultMaxChangeAutonomous,
		CircuitBreakerWindow:    DefaultCircuitBreakerWindow,
		CircuitBreakerThreshold: DefaultCircuitBreakerThreshold,
		RewardWeights:           DefaultRewardWeights(),
		DefaultBlockTimeMs:      DefaultBlockTimeMs,
		DefaultBaseGasPrice:     DefaultBaseGasPrice,
		DefaultValidatorSetSize: DefaultValidatorSetSize,
	}
}

// Validate performs basic validation of RL consensus parameters.
func (p Params) Validate() error {
	if p.ObservationInterval < 1 {
		return fmt.Errorf("observation interval must be >= 1, got %d", p.ObservationInterval)
	}
	if p.ObservationInterval > MaxObservationInterval {
		return fmt.Errorf("observation interval must be <= %d, got %d", MaxObservationInterval, p.ObservationInterval)
	}
	if !ValidAgentMode(p.AgentMode) {
		return fmt.Errorf("invalid agent mode: %d", p.AgentMode)
	}
	// The per-step change bounds are fractions of the current value. No message writes these fields; the values stored on
	// both networks are the defaults (0.10 and 0.25), which pass.
	for _, mc := range []struct{ name, v string }{
		{"max_change_conservative", p.MaxChangeConservative},
		{"max_change_autonomous", p.MaxChangeAutonomous},
	} {
		d, err := math.LegacyNewDecFromStr(mc.v)
		if err != nil {
			return fmt.Errorf("invalid %s: %w", mc.name, err)
		}
		if d.IsNegative() || d.GT(math.LegacyOneDec()) {
			return fmt.Errorf("%s must be between 0 and 1, got %s", mc.name, d)
		}
	}
	if p.DefaultValidatorSetSize < 1 || p.DefaultValidatorSetSize > MaxDefaultValidatorSetSize {
		return fmt.Errorf("default_validator_set_size must be between 1 and %d, got %d",
			MaxDefaultValidatorSetSize, p.DefaultValidatorSetSize)
	}
	if p.CircuitBreakerWindow < 10 {
		return fmt.Errorf("circuit breaker window must be >= 10, got %d", p.CircuitBreakerWindow)
	}
	// Bounds on the three fields set only by genesis or an upgrade handler. No message writes them, the values stored on every
	// network are the defaults, and those pass.
	threshold, err := math.LegacyNewDecFromStr(p.CircuitBreakerThreshold)
	if err != nil {
		return fmt.Errorf("invalid circuit_breaker_threshold: %w", err)
	}
	if threshold.IsNegative() || threshold.GT(math.LegacyOneDec()) {
		return fmt.Errorf("circuit_breaker_threshold must be between 0 and 1, got %s", threshold)
	}
	gasPrice, err := math.LegacyNewDecFromStr(p.DefaultBaseGasPrice)
	if err != nil {
		return fmt.Errorf("invalid default_base_gas_price: %w", err)
	}
	if gasPrice.IsNegative() {
		return fmt.Errorf("default_base_gas_price must not be negative, got %s", gasPrice)
	}
	if p.DefaultBlockTimeMs <= 0 {
		return fmt.Errorf("default_block_time_ms must be positive, got %d", p.DefaultBlockTimeMs)
	}
	if err := p.RewardWeights.Validate(); err != nil {
		return err
	}
	if p.GasFloorApplyEnabled {
		if _, err := ValidateGasFloorBand(p.GasFloorMin, p.GasFloorMax, p.GasFloorMaxStepChange); err != nil {
			return err
		}
	}
	return nil
}

// MaxChangeForMode returns the maximum parameter change allowed for the
// current agent mode as a LegacyDec. Shadow and Paused modes return zero
// (no changes applied).
func (p Params) MaxChangeForMode() math.LegacyDec {
	switch p.AgentMode {
	case AgentModeConservative:
		d, err := math.LegacyNewDecFromStr(p.MaxChangeConservative)
		if err != nil {
			return math.LegacyZeroDec()
		}
		return d
	case AgentModeAutonomous:
		d, err := math.LegacyNewDecFromStr(p.MaxChangeAutonomous)
		if err != nil {
			return math.LegacyZeroDec()
		}
		return d
	default:
		// Shadow and Paused: no changes applied.
		return math.LegacyZeroDec()
	}
}
