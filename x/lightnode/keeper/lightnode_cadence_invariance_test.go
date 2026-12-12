package keeper

// Written by the light node session against the v3.2.2 harness; the monthly
// bound it demands ships in v3.2.3 behind lightnode-monthly-cap.
//
// Expected result: FAILS on HEAD, where the ceiling is max_reward_per_block_per_node,
// and PASSES once the ceiling is max_reward_per_month_per_node prorated over
// ctx.BlockTime(). That flip is the point: the decision is "2,000 QOR per month per
// active node", and a per-block constant only honours it at the one cadence it was
// derived at.
//
// Why TestActiveNodeEarnsTheIntendedMonthlyCap does not catch this: it builds its
// month as 2_592_000*100/222 blocks, i.e. at 2.22 s/block, the same cadence 1713
// uqor/block was derived from. It confirms the derivation, not the decision.
// Mainnet measured 3.2151 s/block on 2026-10-14 (h 3,466,119 -> 3,506,119), where
// 1713 uqor/block pays ~1,381 QOR/month.

import (
	"testing"
	"time"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/lightnode/types"
)

// monthEarned runs one node through 30 days of wall-clock time at the given
// cadence, heartbeating on its 1,000-block interval with every window carrying
// far more than it may earn, and returns what it was credited.
func monthEarned(t *testing.T, msPerBlock int64) sdkmath.Int {
	t.Helper()
	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	bank.set(moduleAddrOf(types.ModuleName), mainnetPool)

	at := func(h int64) sdk.Context {
		return ctx.WithBlockHeight(h).WithBlockTime(time.Unix(1_767_225_600+h*msPerBlock/1000, 0).UTC())
	}
	k.EnsureRewardPoolInitialized(at(1000))

	addr := operatorAddr(1)
	register(t, k, at(1000), bank, addr, 1000)

	const step = int64(1000)
	monthBlocks := int64(2_592_000*1000/msPerBlock/step) * step
	for h := int64(2000); h <= 1000+monthBlocks; h += step {
		bank.add(moduleAddrOf(types.ModuleName), epochLump)
		if err := k.RecordHeartbeat(at(h), addr, h); err != nil {
			t.Fatalf("RecordHeartbeat at %d: %v", h, err)
		}
		if err := k.EndBlocker(at(h)); err != nil {
			t.Fatalf("EndBlocker at %d: %v", h, err)
		}
	}
	return k.GetAccumulatedRewards(ctx, addr)
}

// A month of operation pays the decided 2,000 QOR whatever the block cadence:
// the cadence the bound was derived at (2.22 s), the August measurement (2.32 s),
// and the October measurement (3.2151 s, rounded to 3.215).
func TestMonthlyCeilingIsIndependentOfBlockCadence(t *testing.T) {
	prev := MonthlyCapEnabled
	MonthlyCapEnabled = func(sdk.Context) bool { return true }
	defer func() { MonthlyCapEnabled = prev }()
	want := sdkmath.NewInt(2_000_000_000) // 2,000 QOR
	lo, hi := want.MulRaw(99).QuoRaw(100), want.MulRaw(101).QuoRaw(100)

	for _, ms := range []int64{2220, 2320, 3215} {
		got := monthEarned(t, ms)
		if got.LT(lo) || got.GT(hi) {
			t.Errorf("at %d ms/block a month paid %s QOR, want ~2,000 (the decision), "+
				"not whatever a per-block constant happens to imply at this cadence",
				ms, qor(got))
		}
	}
}

// Below the switch the per-block bound still applies, so history replays: at
// 3.215 s/block a month pays what 1,713 uqor/block implies (~1,381 QOR).
func TestPerBlockBoundBelowTheSwitch(t *testing.T) {
	prev := MonthlyCapEnabled
	MonthlyCapEnabled = nil
	defer func() { MonthlyCapEnabled = prev }()
	got := monthEarned(t, 3215)
	lo, hi := sdkmath.NewInt(1_360_000_000), sdkmath.NewInt(1_400_000_000)
	if got.LT(lo) || got.GT(hi) {
		t.Fatalf("below the switch a month at 3.215 s/block paid %s QOR, want ~1,381", qor(got))
	}
}
