package types

import "fmt"

// GenesisState defines the multilayer module's genesis state
type GenesisState struct {
	Params  Params        `json:"params"`
	Layers  []LayerConfig `json:"layers"`
	Anchors []StateAnchor `json:"anchors"`
	// AnchorReplayGuard carries the external anchor replay records
	// (multilayer-anchor-height-monotonic); omitted when there are none.
	AnchorReplayGuard *AnchorReplayGuard `json:"anchor_replay_guard,omitempty"`
}

// AnchorReplayGuard is the exported form of the replay records: the signed
// bytes digests of rolled-back anchors, the rolled-back heights not yet
// anchored again, and each layer's external anchor high-water mark.
type AnchorReplayGuard struct {
	RejectedDigests   []LayerDigest `json:"rejected_digests,omitempty"`
	RolledBackHeights []LayerHeight `json:"rolled_back_heights,omitempty"`
	ExternalHighs     []LayerHeight `json:"external_highs,omitempty"`
}

// LayerDigest is a layer id with a sha256 digest.
type LayerDigest struct {
	LayerID string `json:"layer_id"`
	Digest  []byte `json:"digest"`
}

// LayerHeight is a layer id with a layer height.
type LayerHeight struct {
	LayerID string `json:"layer_id"`
	Height  uint64 `json:"height"`
}

// DefaultGenesisState returns the default genesis state for the multi-layer architecture module
func DefaultGenesisState() *GenesisState {
	return &GenesisState{
		Params:  DefaultParams(),
		Layers:  []LayerConfig{},
		Anchors: []StateAnchor{},
	}
}

// Validate performs basic validation of the genesis state
func (gs GenesisState) Validate() error {
	if err := gs.Params.Validate(); err != nil {
		return fmt.Errorf("invalid params: %w", err)
	}

	// Validate layer uniqueness
	layerIDs := make(map[string]bool)
	for _, layer := range gs.Layers {
		if layer.LayerID == "" {
			return fmt.Errorf("layer has empty layer_id")
		}
		if layerIDs[layer.LayerID] {
			return fmt.Errorf("duplicate layer_id: %s", layer.LayerID)
		}
		layerIDs[layer.LayerID] = true

		if layer.LayerType != LayerTypeSidechain && layer.LayerType != LayerTypePaychain {
			return fmt.Errorf("layer %s has invalid type: %s", layer.LayerID, layer.LayerType)
		}
	}

	// Validate anchors reference existing layers
	for _, anchor := range gs.Anchors {
		if anchor.LayerID == "" {
			return fmt.Errorf("anchor has empty layer_id")
		}
		if !layerIDs[anchor.LayerID] {
			return fmt.Errorf("anchor references non-existent layer: %s", anchor.LayerID)
		}
		if len(anchor.StateRoot) == 0 {
			return fmt.Errorf("anchor for layer %s at height %d has empty state root", anchor.LayerID, anchor.LayerHeight)
		}
	}

	if g := gs.AnchorReplayGuard; g != nil {
		for _, d := range g.RejectedDigests {
			if !layerIDs[d.LayerID] || len(d.Digest) != 32 {
				return fmt.Errorf("anchor replay guard: invalid rejected digest for layer %q", d.LayerID)
			}
		}
		for _, lists := range [][]LayerHeight{g.RolledBackHeights, g.ExternalHighs} {
			for _, h := range lists {
				if !layerIDs[h.LayerID] {
					return fmt.Errorf("anchor replay guard: unknown layer %q", h.LayerID)
				}
			}
		}
	}

	return nil
}
