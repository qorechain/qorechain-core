package types

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// A genesis without a running round exports exactly as before the round
// fields existed: both are omitted.
func TestGenesisWithoutRoundOmitsTheFields(t *testing.T) {
	bz, err := json.Marshal(testGenesis(t))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(bz), "settle_round") || strings.Contains(string(bz), "settle_pending") {
		t.Fatalf("round fields in an export without a round: %s", bz)
	}
}

func TestGenesisSettleRoundValidation(t *testing.T) {
	op := sdk.AccAddress(bytes.Repeat([]byte{3}, 20)).String()
	val := sdk.ValAddress(bytes.Repeat([]byte{2}, 20)).String()
	withRound := func(phase uint32, owed int64, pending ...SettlePending) GenesisState {
		g := testGenesis(t)
		g.SettleRound = &SettleRound{Phase: phase, From: 100, Now: 200, Period: 100, StartHeight: 7, Enabled: true,
			Base: math.LegacyNewDec(1000), Validators: []ValidatorPart{{Validator: val, Rate: math.LegacyNewDec(300)}},
			TotalOwed: math.NewInt(owed), Funded: math.ZeroInt(), ToMint: math.ZeroInt()}
		g.SettlePending = pending
		return g
	}
	ok := withRound(SettlePhaseOwed, 5, SettlePending{LockID: 1, Owed: math.NewInt(2)}, SettlePending{Operator: op, Owed: math.NewInt(3)})
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	bz, _ := json.Marshal(ok)
	var back GenesisState
	if err := json.Unmarshal(bz, &back); err != nil {
		t.Fatal(err)
	}
	if bz2, _ := json.Marshal(back); !bytes.Equal(bz, bz2) {
		t.Fatalf("round trip changed the bytes\n%s\n%s", bz, bz2)
	}
	credit := withRound(SettlePhaseCredit, 9, SettlePending{LockID: 1, Owed: math.NewInt(2)})
	credit.SettleRound.Funded, credit.SettleRound.ToMint = math.NewInt(9), math.NewInt(4)
	if err := credit.Validate(); err != nil {
		t.Fatalf("phase 2 with part of the entries credited: %v", err)
	}

	bad := map[string]GenesisState{
		"owed pass short":   withRound(SettlePhaseOwed, 6, SettlePending{LockID: 1, Owed: math.NewInt(2)}),
		"pending over owed": withRound(SettlePhaseCredit, 1, SettlePending{LockID: 1, Owed: math.NewInt(2)}),
		"duplicate lock":    withRound(SettlePhaseOwed, 4, SettlePending{LockID: 1, Owed: math.NewInt(2)}, SettlePending{LockID: 1, Owed: math.NewInt(2)}),
		"duplicate operator": withRound(SettlePhaseOwed, 4, SettlePending{Operator: op, Owed: math.NewInt(2)},
			SettlePending{Operator: op, Owed: math.NewInt(2)}),
		"both names":    withRound(SettlePhaseOwed, 2, SettlePending{LockID: 1, Operator: op, Owed: math.NewInt(2)}),
		"no name":       withRound(SettlePhaseOwed, 2, SettlePending{Owed: math.NewInt(2)}),
		"negative owed": withRound(SettlePhaseOwed, 0, SettlePending{LockID: 1, Owed: math.NewInt(-1)}),
		"bad phase":     withRound(3, 0),
		"funded in owed": func() GenesisState {
			g := withRound(SettlePhaseOwed, 0)
			g.SettleRound.Funded = math.NewInt(1)
			return g
		}(),
		"funded > owed": func() GenesisState {
			g := withRound(SettlePhaseCredit, 1)
			g.SettleRound.Funded = math.NewInt(2)
			return g
		}(),
		"bad period": func() GenesisState { g := withRound(SettlePhaseOwed, 0); g.SettleRound.Period = 1; return g }(),
		"bad validator": func() GenesisState {
			g := withRound(SettlePhaseOwed, 0)
			g.SettleRound.Validators[0].Validator = op
			return g
		}(),
	}
	for name, g := range bad {
		if err := g.Validate(); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}
