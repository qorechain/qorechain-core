package keeper

import (
	"testing"

	sdkmath "cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	stakingtypes "github.com/cosmos/cosmos-sdk/x/staking/types"

	"github.com/qorechain/qorechain-core/x/reputation/types"
)

// About ten refundable junk proposals that never reach quorum
// flushed a non-voting validator's participation window to zero. From
// reputation-gov-participation-quorum only proposals that reached quorum
// count; below the switch every ended proposal counts, as before.

// junkScenario: validator A votes on 3 real proposals (quorum reached), then
// 10 junk proposals end without quorum and without A's vote.
func junkScenario(t *testing.T, fix bool) (types.ValidatorReputation, []byte) {
	t.Helper()
	k, ctx, _ := setupRepV2(t, true)
	reached := map[uint64]bool{1: true, 2: true, 3: true}
	k.SetGovParticipationQuorumGate(
		func(sdk.Context) bool { return fix },
		func(_ sdk.Context, id uint64) bool { return reached[id] },
	)
	valA, consA := bondedValidator(t, 1, stakingtypes.Bonded, 100)
	k.SetStakingReader(&fakeStaking{vals: []stakingtypes.Validator{valA}})
	k.SetValidatorReputation(ctx, types.ValidatorReputation{Address: sdk.ConsAddress(consA).String(), JoinedAtHeight: 1})
	opA, _ := sdk.ValAddressFromBech32(valA.OperatorAddress)
	h := NewHooks(k)

	for p := uint64(1); p <= 3; p++ {
		if err := h.AfterProposalVote(ctx, p, sdk.AccAddress(opA)); err != nil {
			t.Fatal(err)
		}
		if err := h.AfterProposalVotingPeriodEnded(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	for p := uint64(100); p < 110; p++ { // junk, no quorum
		if err := h.AfterProposalVotingPeriodEnded(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	rep, _ := k.GetValidatorReputation(ctx, sdk.ConsAddress(consA).String())
	window := ctx.KVStore(k.storeKey).Get(govParticipationKey(opA))
	return rep, window
}

func TestJunkProposalsDoNotDiluteParticipation(t *testing.T) {
	rep, window := junkScenario(t, true)
	if rep.GovParticipation != sdkmath.LegacyOneDec().String() {
		t.Fatalf("participation diluted by junk proposals: %s (window %v)", rep.GovParticipation, window)
	}
	if len(window) != 3 {
		t.Fatalf("window %v, want the 3 quorum proposals only", window)
	}
}

// Below the switch the v3.2.8 behaviour replays: every ended proposal counts
// and the window is all zeros after ten junk proposals.
func TestBelowTheSwitchUnchanged(t *testing.T) {
	rep, window := junkScenario(t, false)
	if rep.GovParticipation != sdkmath.LegacyZeroDec().String() {
		t.Fatalf("below the switch participation %s, want 0 (window %v)", rep.GovParticipation, window)
	}
	if len(window) != GovParticipationWindow {
		t.Fatalf("window len %d", len(window))
	}
}

// A proposal that reached quorum still counts a missed vote, and the marks of
// a junk proposal are consumed.
func TestQuorumProposalStillCountsAbstainers(t *testing.T) {
	k, ctx, _ := setupRepV2(t, true)
	k.SetGovParticipationQuorumGate(
		func(sdk.Context) bool { return true },
		func(_ sdk.Context, id uint64) bool { return id == 1 },
	)
	valA, consA := bondedValidator(t, 1, stakingtypes.Bonded, 100)
	valB, _ := bondedValidator(t, 2, stakingtypes.Bonded, 100)
	k.SetStakingReader(&fakeStaking{vals: []stakingtypes.Validator{valA, valB}})
	k.SetValidatorReputation(ctx, types.ValidatorReputation{Address: sdk.ConsAddress(consA).String(), JoinedAtHeight: 1})
	opA, _ := sdk.ValAddressFromBech32(valA.OperatorAddress)
	opB, _ := sdk.ValAddressFromBech32(valB.OperatorAddress)
	h := NewHooks(k)

	// Proposal 2 does not reach quorum; B's mark on it must be consumed.
	if err := h.AfterProposalVote(ctx, 2, sdk.AccAddress(opB)); err != nil {
		t.Fatal(err)
	}
	if err := h.AfterProposalVotingPeriodEnded(ctx, 2); err != nil {
		t.Fatal(err)
	}
	if ctx.KVStore(k.storeKey).Has(govVoteKey(2, opB)) {
		t.Fatal("vote mark of a proposal without quorum not consumed")
	}
	// Proposal 1 reaches quorum; A did not vote.
	if err := h.AfterProposalVotingPeriodEnded(ctx, 1); err != nil {
		t.Fatal(err)
	}
	rep, _ := k.GetValidatorReputation(ctx, sdk.ConsAddress(consA).String())
	if rep.GovParticipation != sdkmath.LegacyZeroDec().String() {
		t.Fatalf("missed vote on a quorum proposal not counted: %+v", rep)
	}
	if w := ctx.KVStore(k.storeKey).Get(govParticipationKey(opA)); len(w) != 1 {
		t.Fatalf("window %v", w)
	}
}
