package types

import (
	"testing"

	"github.com/cosmos/cosmos-sdk/types/bech32"
)

var testStaker, _ = bech32.ConvertAndEncode("qor", make([]byte, 20))

func goodPosition(id string) BTCStakingPosition {
	return BTCStakingPosition{ID: id, StakerAddress: testStaker, BTCTxHash: "ab", AmountSatoshis: 100_000, Status: PositionStatusActive}
}

// The positions of a genesis are validated.
func TestGenesisPositions(t *testing.T) {
	g := DefaultGenesisState()
	g.Positions = []BTCStakingPosition{goodPosition("p1"), goodPosition("p2")}
	if err := g.Validate(); err != nil {
		t.Fatalf("valid positions: %v", err)
	}
	for name, mut := range map[string]func(*BTCStakingPosition){
		"empty id":        func(p *BTCStakingPosition) { p.ID = "" },
		"duplicate id":    func(p *BTCStakingPosition) { p.ID = "p1" },
		"bad staker":      func(p *BTCStakingPosition) { p.StakerAddress = "not-bech32" },
		"zero amount":     func(p *BTCStakingPosition) { p.AmountSatoshis = 0 },
		"negative unbond": func(p *BTCStakingPosition) { p.UnbondingHeight = -1 },
		"unknown status":  func(p *BTCStakingPosition) { p.Status = "lost" },
	} {
		g := DefaultGenesisState()
		bad := goodPosition("p2")
		mut(&bad)
		g.Positions = []BTCStakingPosition{goodPosition("p1"), bad}
		if err := g.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
