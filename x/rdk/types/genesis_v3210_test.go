package types

import (
	"bytes"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

func v3210Rollup(id string) RollupConfig {
	return RollupConfig{
		RollupID: id, Creator: sdk.AccAddress(bytes.Repeat([]byte{7}, 20)).String(), Profile: ProfileDeFi,
		SettlementMode: SettlementOptimistic, SequencerConfig: SequencerConfig{Mode: SequencerDedicated},
		DABackend: DANative, BlockTimeMs: 1000, MaxTxPerBlock: 100, GasConfig: DefaultRollupGasConfig(), VMType: "evm",
		ProofConfig: ProofConfig{System: ProofSystemFraud, ChallengeWindowSec: 604800},
		StakeAmount: 10_000_000_000, EscrowAmount: 9_900_000_000,
	}
}

// A genesis file cannot credit a rollup's escrow ledger with more than the
// rollup escrowed, repeat a rollup id, name a creator that is not an account
// or carry a negative escrow figure.
func TestGenesisRollupEscrowAndIdentityBounds(t *testing.T) {
	base := func() *GenesisState {
		gs := DefaultGenesisState()
		gs.Rollups = []RollupConfig{v3210Rollup("r1")}
		gs.EscrowLedger = []RollupEscrowEntry{{RollupID: "r1", Amount: 9_900_000_000}}
		return gs
	}
	if err := base().Validate(); err != nil {
		t.Fatalf("honest genesis refused: %v", err)
	}
	for name, mod := range map[string]func(*GenesisState){
		"ledger above escrow": func(g *GenesisState) { g.EscrowLedger[0].Amount = 9_900_000_001 },
		"ledger arbitrary":    func(g *GenesisState) { g.EscrowLedger[0].Amount = 1 << 62 },
		"duplicate rollup id": func(g *GenesisState) { g.Rollups = append(g.Rollups, v3210Rollup("r1")) },
		"creator not bech32":  func(g *GenesisState) { g.Rollups[0].Creator = "qor1abc" },
		"creator empty":       func(g *GenesisState) { g.Rollups[0].Creator = "" },
		"negative escrow":     func(g *GenesisState) { g.Rollups[0].EscrowAmount = -1 },
		"legacy above the stake": func(g *GenesisState) {
			g.Rollups[0].EscrowAmount = 0
			g.EscrowLedger[0].Amount = 10_000_000_001
		},
	} {
		gs := base()
		mod(gs)
		if err := gs.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// States a running chain reaches stay valid: a fraud-proof reward lowers the
// stake below the escrow figure while the ledger is debited alongside; a
// record written before the creation burn has escrow 0 and a ledger up to
// its stake; a drained ledger is 0.
func TestGenesisRollupEscrowAcceptsChainStates(t *testing.T) {
	slashed := v3210Rollup("slashed")
	slashed.StakeAmount = 9_000_000_000 // below EscrowAmount after a reward
	legacy := v3210Rollup("legacy")
	legacy.EscrowAmount = 0
	drained := v3210Rollup("drained")
	gs := DefaultGenesisState()
	gs.Rollups = []RollupConfig{slashed, legacy, drained}
	gs.EscrowLedger = []RollupEscrowEntry{
		{RollupID: "slashed", Amount: 8_900_000_000},
		{RollupID: "legacy", Amount: 10_000_000_000},
		{RollupID: "drained", Amount: 0},
	}
	if err := gs.Validate(); err != nil {
		t.Fatal(err)
	}
}
