package app

import (
	"testing"

	"cosmossdk.io/math"

	govv1 "github.com/cosmos/cosmos-sdk/x/gov/types/v1"
)

// The quorum rule on a stored tally matches x/gov's.
func TestTallyReachedQuorum(t *testing.T) {
	q := math.LegacyMustNewDecFromStr("0.334")
	tally := func(yes, abstain, no, veto string) govv1.TallyResult {
		return govv1.TallyResult{YesCount: yes, AbstainCount: abstain, NoCount: no, NoWithVetoCount: veto}
	}
	cases := []struct {
		name   string
		t      govv1.TallyResult
		bonded int64
		want   bool
	}{
		{"no votes", tally("0", "0", "0", "0"), 1000, false},
		{"just under", tally("333", "0", "0", "0"), 1000, false},
		{"exactly quorum", tally("334", "0", "0", "0"), 1000, true},
		{"abstain counts", tally("0", "200", "100", "34"), 1000, true},
		{"no bonded stake", tally("10", "0", "0", "0"), 0, false},
		{"empty strings", govv1.TallyResult{}, 1000, false},
		{"undecodable", tally("x", "0", "0", "0"), 1000, false},
	}
	for _, c := range cases {
		if got := tallyReachedQuorum(c.t, math.NewInt(c.bonded), q); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}
