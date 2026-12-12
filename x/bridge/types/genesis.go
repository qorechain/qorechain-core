package types

import (
	"fmt"

	pqctypes "github.com/qorechain/qorechain-core/x/pqc/types"
)

// GenesisState defines the bridge module's genesis state.
type GenesisState struct {
	Config       BridgeConfig          `json:"config"`
	ChainConfigs []ChainConfig         `json:"chain_configs"`
	Validators   []BridgeValidator     `json:"validators"`
	Operations   []BridgeOperation     `json:"operations"`
	Locked       []LockedAmount        `json:"locked"`
	Breakers     []CircuitBreakerState `json:"circuit_breakers"`
	// QCB is the v3.2.9 bridge state. Absent (nil) below the qcb-routes
	// switch, so an export taken before v3.2.9 is byte-identical.
	QCB *QCBGenesis `json:"qcb,omitempty"`
}

// DefaultGenesisState returns the default genesis state for the bridge module.
func DefaultGenesisState() *GenesisState {
	return &GenesisState{
		Config:       DefaultBridgeConfig(),
		ChainConfigs: DefaultChainConfigs(),
		Validators:   []BridgeValidator{},
		Operations:   []BridgeOperation{},
		Locked:       []LockedAmount{},
		Breakers:     []CircuitBreakerState{},
	}
}

// Validate performs basic validation of the genesis state.
func (gs GenesisState) Validate() error {
	if gs.Config.MinValidators < 1 {
		return fmt.Errorf("min_validators must be >= 1")
	}
	if gs.Config.AttestationThreshold < 1 {
		return fmt.Errorf("attestation threshold must be >= 1")
	}
	if gs.Config.AttestationThreshold > gs.Config.MinValidators {
		return fmt.Errorf("attestation threshold (%d) cannot exceed min validators (%d)",
			gs.Config.AttestationThreshold, gs.Config.MinValidators)
	}
	if _, err := ParseStoredAmount(gs.Config.LargeTransferThreshold); err != nil {
		return fmt.Errorf("large_transfer_threshold: %w", err)
	}
	// The same rules the admin messages apply at run time, so a
	// genesis file cannot install what a transaction would be refused for.
	chains := make(map[string]bool, len(gs.ChainConfigs))
	for _, cc := range gs.ChainConfigs {
		if cc.ChainID == "" {
			return fmt.Errorf("chain config has empty chain_id")
		}
		if err := cc.Validate(); err != nil {
			return err
		}
		if chains[cc.ChainID] {
			return fmt.Errorf("chain config %s appears twice", cc.ChainID)
		}
		chains[cc.ChainID] = true
	}
	// A bridge validator with a degenerate ML-DSA-87 key (t1 all zero) is
	// refused at genesis as at registration (QSR-REGRESSION-B).
	for _, v := range gs.Validators {
		if pqctypes.IsDegeneratePublicKey(pqctypes.AlgorithmDilithium5, v.PQCPubkey) {
			return fmt.Errorf("bridge validator %s has a degenerate ML-DSA-87 key", v.Address)
		}
	}
	lockedSeen := make(map[string]bool, len(gs.Locked))
	for _, la := range gs.Locked {
		if err := la.Validate(); err != nil {
			return err
		}
		key := la.Chain + "/" + la.Asset
		if lockedSeen[key] {
			return fmt.Errorf("locked amount %s appears twice", key)
		}
		lockedSeen[key] = true
	}
	if gs.QCB != nil {
		if err := gs.QCB.Validate(); err != nil {
			return fmt.Errorf("qcb: %w", err)
		}
	}
	breakers := make(map[string]bool, len(gs.Breakers))
	for _, cb := range gs.Breakers {
		if err := cb.Validate(); err != nil {
			return err
		}
		if breakers[cb.Chain] {
			return fmt.Errorf("circuit breaker %s appears twice", cb.Chain)
		}
		breakers[cb.Chain] = true
	}
	return nil
}
