package keeper

import (
	"testing"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/burn/types"
)

// liabilityStub answers what the distribution module owes. owed is the v3.2.0
// TotalOwed answer; claims, when set, is the corrected ClaimsOwed answer
// (otherwise ClaimsOwed answers owed too).
type liabilityStub struct {
	owed   math.Int
	claims *math.Int
}

func (l liabilityStub) TotalOwed(sdk.Context) math.Int { return l.owed }
func (l liabilityStub) ClaimsOwed(sdk.Context) math.Int {
	if l.claims != nil {
		return *l.claims
	}
	return l.owed
}

// The snapshot is the difference between what the distribution module HOLDS
// and what it OWES: rewards, commission and the community pool are claims, and
// everything above them was put there by a plain transfer and can never be
// withdrawn. It is taken once, and a second call leaves it untouched.
func TestStrandedSnapshotIsBalanceMinusLiabilities(t *testing.T) {
	k, ctx, bank := setupBurnKeeperWithLiability(t, math.NewInt(37_145_653_014_440))
	bank.set(k.distributionModuleAddress(), math.NewInt(47_639_699_464_095))

	rec := k.EnsureStrandedSnapshot(ctx)
	want := math.NewInt(47_639_699_464_095 - 37_145_653_014_440)
	if !rec.Reserved.Equal(want) {
		t.Fatalf("snapshot recorded %s, want %s", rec.Reserved, want)
	}
	if !rec.Initialized {
		t.Fatal("snapshot not marked initialized")
	}

	// Idempotent: the balance grows, the record does not move.
	bank.set(k.distributionModuleAddress(), math.NewInt(99_000_000_000_000))
	if again := k.EnsureStrandedSnapshot(ctx); !again.Reserved.Equal(want) {
		t.Fatalf("second snapshot moved the record to %s", again.Reserved)
	}
}

// A module that owes more than it holds records nothing rather than inventing
// a releasable amount.
func TestStrandedSnapshotNeverGoesNegative(t *testing.T) {
	k, ctx, bank := setupBurnKeeperWithLiability(t, math.NewInt(100))
	bank.set(k.distributionModuleAddress(), math.NewInt(40))
	if rec := k.EnsureStrandedSnapshot(ctx); !rec.Reserved.IsZero() {
		t.Fatalf("recorded %s from a module that owes more than it holds", rec.Reserved)
	}
}

// Releasing is bounded by the record, drains it, and is refused before the
// snapshot exists.
func TestReleaseIsBoundedByTheRecord(t *testing.T) {
	k, ctx, bank := setupBurnKeeperWithLiability(t, math.NewInt(0))
	dest := sdk.AccAddress([]byte("a-destination-acct00")).String()

	if err := k.ReleaseStranded(ctx, math.NewInt(1), dest); err == nil {
		t.Fatal("released before the snapshot was taken")
	}

	bank.set(k.distributionModuleAddress(), math.NewInt(1_000))
	k.EnsureStrandedSnapshot(ctx)

	if err := k.ReleaseStranded(ctx, math.NewInt(1_001), dest); err == nil {
		t.Fatal("released more than was recorded")
	}
	if err := k.ReleaseStranded(ctx, math.NewInt(600), dest); err != nil {
		t.Fatalf("release: %v", err)
	}
	rec := k.GetStrandedRewards(ctx)
	if !rec.Reserved.Equal(math.NewInt(400)) || !rec.Released.Equal(math.NewInt(600)) {
		t.Fatalf("after releasing 600: reserved %s released %s", rec.Reserved, rec.Released)
	}
	if err := k.ReleaseStranded(ctx, math.NewInt(401), dest); err == nil {
		t.Fatal("released more than what was left")
	}
	if got := bank.get(dest); !got.Equal(math.NewInt(600)) {
		t.Fatalf("destination received %s", got)
	}
	if err := k.ReleaseStranded(ctx, math.NewInt(0), dest); err == nil {
		t.Fatal("released a zero amount")
	}
}

// The message refuses anyone but the governance authority.
func TestOnlyGovernanceMayRelease(t *testing.T) {
	k, ctx, bank := setupBurnKeeperWithLiability(t, math.NewInt(0))
	bank.set(k.distributionModuleAddress(), math.NewInt(1_000))
	k.EnsureStrandedSnapshot(ctx)

	gov := k.Authority()
	other := sdk.AccAddress([]byte("somebody-else-acct00")).String()
	dest := sdk.AccAddress([]byte("a-destination-acct00")).String()
	srv := NewMsgServerImpl(k, gov)

	if _, err := srv.ReleaseStrandedRewards(ctx, &types.MsgReleaseStrandedRewards{
		Authority: other, Amount: "100", Destination: dest,
	}); err == nil {
		t.Fatal("a non-authority release was accepted")
	}
	if _, err := srv.ReleaseStrandedRewards(ctx, &types.MsgReleaseStrandedRewards{
		Authority: gov, Amount: "100", Destination: dest,
	}); err != nil {
		t.Fatalf("the authority was refused: %v", err)
	}
}
