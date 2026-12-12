package keeper

import (
	"encoding/json"
	"testing"

	sdkmath "cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"github.com/qorechain/qorechain-core/x/reputation/types"
)

// A validator bonded after its last rescore epoch has no
// reputation record. A proposal settled in that time, and a slash, must still
// count (reputation-gov-participation-complete), and a genesis export must
// carry the participation windows.

func setupRep0758(t *testing.T, fix bool) (*Keeper, sdk.Context) {
	t.Helper()
	k, ctx, _ := setupRepV2(t, true)
	k.SetGovParticipationCompleteGate(func(sdk.Context) bool { return fix })
	return k, ctx
}

// A new validator votes on a proposal that ends before its first record: the
// first rescore computes C from the window (1.0), not the neutral 0.5.
func TestFirstRescoreReadsTheWindow(t *testing.T) {
	for _, fix := range []bool{false, true} {
		k, ctx := setupRep0758(t, fix)
		valA, consA := bondedValidator(t, 1, stakingtypes.Bonded, 100)
		k.SetStakingReader(&fakeStaking{vals: []stakingtypes.Validator{valA}})
		opA, _ := sdk.ValAddressFromBech32(valA.OperatorAddress)
		h := NewHooks(k)

		if err := h.AfterProposalVote(ctx, 1, sdk.AccAddress(opA)); err != nil {
			t.Fatal(err)
		}
		if err := h.AfterProposalVotingPeriodEnded(ctx, 1); err != nil {
			t.Fatal(err)
		}
		if _, found := k.GetValidatorReputation(ctx, sdk.ConsAddress(consA).String()); found {
			t.Fatal("settling a proposal must not create the record")
		}
		if err := k.rescoreBondedSet(ctx, k.GetParams(ctx)); err != nil {
			t.Fatal(err)
		}
		rep, _ := k.GetValidatorReputation(ctx, sdk.ConsAddress(consA).String())
		want := sdkmath.LegacyOneDec().String()
		if !fix {
			want = neutralScore.String() // the v3.2.8 behaviour, replayed below the switch
		}
		if rep.ContributionScore != want {
			t.Fatalf("fix=%v: contribution %s, want %s (record %+v)", fix, rep.ContributionScore, want, rep)
		}
		if fix && rep.GovParticipation != sdkmath.LegacyOneDec().String() {
			t.Fatalf("participation not recorded: %+v", rep)
		}
		if !fix && rep.GovParticipation != "" {
			t.Fatalf("below the switch the record must not change: %+v", rep)
		}
	}
}

// A record that exists keeps its participation as before.
func TestExistingRecordUnchanged(t *testing.T) {
	k, ctx := setupRep0758(t, true)
	valA, consA := bondedValidator(t, 1, stakingtypes.Bonded, 100)
	k.SetStakingReader(&fakeStaking{vals: []stakingtypes.Validator{valA}})
	k.SetValidatorReputation(ctx, types.ValidatorReputation{Address: sdk.ConsAddress(consA).String(), JoinedAtHeight: 1})
	h := NewHooks(k)
	for p := uint64(1); p <= 2; p++ { // never votes
		if err := h.AfterProposalVotingPeriodEnded(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	if err := k.rescoreBondedSet(ctx, k.GetParams(ctx)); err != nil {
		t.Fatal(err)
	}
	rep, _ := k.GetValidatorReputation(ctx, sdk.ConsAddress(consA).String())
	if rep.GovParticipation != sdkmath.LegacyZeroDec().String() || rep.ContributionScore != sdkmath.LegacyZeroDec().String() {
		t.Fatalf("%+v", rep)
	}
}

// A slash of a validator with no record is counted from the switch on, and
// dropped (as before) below it.
func TestSlashWithoutRecordCounted(t *testing.T) {
	for _, fix := range []bool{false, true} {
		k, ctx := setupRep0758(t, fix)
		valA, consA := bondedValidator(t, 1, stakingtypes.Bonded, 100)
		k.SetStakingReader(&fakeStaking{vals: []stakingtypes.Validator{valA}})
		opA, _ := sdk.ValAddressFromBech32(valA.OperatorAddress)
		if err := NewHooks(k).BeforeValidatorSlashed(ctx, opA, sdkmath.LegacyNewDecWithPrec(1, 2)); err != nil {
			t.Fatal(err)
		}
		rep, found := k.GetValidatorReputation(ctx, sdk.ConsAddress(consA).String())
		if fix && (!found || rep.SlashingEvents != 1 || rep.JoinedAtHeight != ctx.BlockHeight()) {
			t.Fatalf("slash not counted: found=%v %+v", found, rep)
		}
		if !fix && found {
			t.Fatalf("below the switch a slash must not create a record: %+v", rep)
		}
	}
}

// Export then import carries the windows and the open vote marks.
func TestGenesisCarriesParticipation(t *testing.T) {
	k, ctx := setupRep0758(t, true)
	valA, _ := bondedValidator(t, 1, stakingtypes.Bonded, 100)
	valB, _ := bondedValidator(t, 2, stakingtypes.Bonded, 100)
	k.SetStakingReader(&fakeStaking{vals: []stakingtypes.Validator{valA, valB}})
	opA, _ := sdk.ValAddressFromBech32(valA.OperatorAddress)
	opB, _ := sdk.ValAddressFromBech32(valB.OperatorAddress)
	h := NewHooks(k)
	if err := h.AfterProposalVote(ctx, 1, sdk.AccAddress(opA)); err != nil {
		t.Fatal(err)
	}
	if err := h.AfterProposalVotingPeriodEnded(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if err := h.AfterProposalVote(ctx, 2, sdk.AccAddress(opB)); err != nil { // still voting
		t.Fatal(err)
	}

	gs := k.ExportGenesis(ctx)
	if len(gs.GovParticipation) != 2 || len(gs.GovVotes) != 1 {
		t.Fatalf("export: %+v", gs)
	}
	bz, err := json.Marshal(gs)
	if err != nil {
		t.Fatal(err)
	}
	var back types.GenesisState
	if err := json.Unmarshal(bz, &back); err != nil {
		t.Fatal(err)
	}
	if err := back.Validate(); err != nil {
		t.Fatalf("exported genesis does not validate: %v", err)
	}

	k2, ctx2 := setupRep0758(t, true)
	k2.InitGenesis(ctx2, back)
	if got, want := k2.ExportGenesis(ctx2), gs; !jsonEqual(t, got, want) {
		t.Fatalf("round trip:\n got %+v\nwant %+v", got, want)
	}
	if w := ctx2.KVStore(k2.storeKey).Get(govParticipationKey(opA)); len(w) != 1 || w[0] != 1 {
		t.Fatalf("window of A after import: %v", w)
	}
	if !ctx2.KVStore(k2.storeKey).Has(govVoteKey(2, opB)) {
		t.Fatal("open vote mark of B lost")
	}
}

// A genesis without the new fields serialises exactly as before.
func TestGenesisWithoutParticipationUnchanged(t *testing.T) {
	bz, err := json.Marshal(types.DefaultGenesisState())
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(bz, &m); err != nil {
		t.Fatal(err)
	}
	if len(m) != 2 || m["params"] == nil || m["validators"] == nil {
		t.Fatalf("default genesis keys changed: %s", bz)
	}
}

func TestGenesisValidation(t *testing.T) {
	valA, _ := bondedValidator(t, 1, stakingtypes.Bonded, 100)
	good := types.DefaultGenesisState()
	good.GovParticipation = []types.GovParticipationWindow{{Validator: valA.OperatorAddress, Marks: "1011"}}
	good.GovVotes = []types.GovVoteMark{{ProposalID: 3, Validator: valA.OperatorAddress}}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*types.GenesisState){
		"bad marks":      func(g *types.GenesisState) { g.GovParticipation[0].Marks = "12" },
		"empty marks":    func(g *types.GenesisState) { g.GovParticipation[0].Marks = "" },
		"long window":    func(g *types.GenesisState) { g.GovParticipation[0].Marks = "10101010101" },
		"bad validator":  func(g *types.GenesisState) { g.GovParticipation[0].Validator = "nope" },
		"dup window":     func(g *types.GenesisState) { g.GovParticipation = append(g.GovParticipation, g.GovParticipation[0]) },
		"dup vote":       func(g *types.GenesisState) { g.GovVotes = append(g.GovVotes, g.GovVotes[0]) },
		"vote validator": func(g *types.GenesisState) { g.GovVotes[0].Validator = "" },
	} {
		g := *good
		g.GovParticipation = append([]types.GovParticipationWindow{}, good.GovParticipation...)
		g.GovVotes = append([]types.GovVoteMark{}, good.GovVotes...)
		mut(&g)
		if err := g.Validate(); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
	if types.GovParticipationWindowLen != GovParticipationWindow {
		t.Fatal("genesis window length differs from the keeper's")
	}
}

func jsonEqual(t *testing.T, a, b interface{}) bool {
	t.Helper()
	x, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	y, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return string(x) == string(y)
}
