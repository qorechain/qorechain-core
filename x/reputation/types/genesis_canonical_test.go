package types

import (
	"bytes"
	"strings"
	"testing"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// The same validator written in upper case (bech32 accepts it) is a
// duplicate in gov_participation and in gov_votes.
func TestGenesisGovParticipationDuplicatesByBytes(t *testing.T) {
	v := sdk.ValAddress(bytes.Repeat([]byte{0x31}, 20)).String()
	up := strings.ToUpper(v)
	gs := DefaultGenesisState()
	gs.GovParticipation = []GovParticipationWindow{{Validator: up, Marks: "1"}}
	if err := gs.Validate(); err != nil {
		t.Fatalf("upper-case validator alone: %v", err)
	}
	gs.GovParticipation = []GovParticipationWindow{{Validator: v, Marks: "1"}, {Validator: up, Marks: "0"}}
	if err := gs.Validate(); err == nil {
		t.Fatal("a validator listed twice (other letter case) passed")
	}
	gs = DefaultGenesisState()
	gs.GovVotes = []GovVoteMark{{ProposalID: 3, Validator: v}, {ProposalID: 3, Validator: up}}
	if err := gs.Validate(); err == nil {
		t.Fatal("a vote mark listed twice (other letter case) passed")
	}
}
