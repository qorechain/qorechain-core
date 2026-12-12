package keeper

// It uses only helpers that file already defines at v3.2.2 HEAD (58293d1).
//
// With lightnode-registration-window (v3.2.4) a node's bound is measured from
// max(LastDistribution, the node's registration). Below the switch the old
// bound still applies, so history replays.
//
// The case, measured on diana 2026-10-18: a node registered at 8,226,279 and
// claimed at 8,226,872 (611 s) was credited 638,824 uqor, the bound for ~828 s.
// The bound counts from the pool's last distribution, which is shared by every
// node and predates this one. On mainnet distributions are rare: EndBlocker
// runs every 100 blocks but only when something is distributable, and with
// little traffic that is mostly the epoch emission (epoch_length 43,200, ~38 h).
// A node registered in the same 100-block window as an epoch accrual is
// credited the bound for the whole ~38 h it did not exist: ~73 QOR at 1713
// uqor/block, ~105 QOR at 2,000 QOR/month. Once per registration, and bounded
// by what is distributable in that run.

import (
	"testing"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/lightnode/types"
)

// registrationWindowCase runs the scenario and returns what the node was
// credited and what it could fairly have earned while it existed.
func registrationWindowCase(t *testing.T, monthly, window bool) (got, fair sdkmath.Int) {
	t.Helper()
	prevM, prevW := MonthlyCapEnabled, RegistrationWindowEnabled
	MonthlyCapEnabled, RegistrationWindowEnabled = nil, nil
	if monthly {
		MonthlyCapEnabled = func(sdk.Context) bool { return true }
	}
	if window {
		RegistrationWindowEnabled = func(sdk.Context) bool { return true }
	}
	defer func() { MonthlyCapEnabled, RegistrationWindowEnabled = prevM, prevW }()

	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	mod := moduleAddrOf(types.ModuleName)
	bank.set(mod, mainnetPool)
	runUpgradeHandler(t, k, ctx, 1)

	// An accrual arrives and is swept into Reserved: no node is registered.
	// This run stamps LastDistribution at height 200.
	bank.add(mod, windowInflow)
	endBlock(t, k, ctx, 200)

	// ~38 h with nothing distributable, as on mainnet between epochs: EndBlocker
	// runs every 100 blocks and does nothing, so LastDistribution stays at 200.
	const epochAt = int64(42_600)
	for h := int64(300); h < epochAt; h += 100 {
		endBlock(t, k, ctx, h)
	}

	// The node registers 50 blocks before the next run, in the same window as
	// an epoch accrual large enough that the bound, not the pool, decides.
	addr := operatorAddr(1)
	const registeredAt = epochAt - 50
	register(t, k, ctx.WithBlockTime(blockTime(registeredAt)), bank, addr, registeredAt)
	bank.add(mod, sdkmath.NewInt(700_000_000)) // 700 QOR, ~one mainnet epoch
	endBlock(t, k, ctx, epochAt)

	got = k.GetAccumulatedRewards(ctx, addr)
	params := k.GetParams(ctx)
	// What it could have earned while it existed: 50 blocks at the per-block
	// bound, or the same span of block time at the monthly bound; allow the
	// larger of the two plus a block.
	existed := epochAt - registeredAt
	fair = params.MaxRewardPerBlock().MulRaw(existed + 1)
	secs := blockTime(epochAt).Unix() - blockTime(registeredAt-1).Unix()
	if m := sdkmath.NewInt(2_000_000_000).MulRaw(secs).QuoRaw(2_592_000); m.GT(fair) {
		fair = m
	}
	return got, fair
}

func TestNewNodeIsNotPaidForTheIntervalBeforeItRegistered(t *testing.T) {
	for _, monthly := range []bool{false, true} {
		got, fair := registrationWindowCase(t, monthly, true)
		if got.GT(fair) {
			t.Errorf("monthly=%v: a node that existed for 50 blocks was credited %s QOR; "+
				"it may earn at most %s QOR", monthly, qor(got), qor(fair))
		}
		if !got.IsPositive() {
			t.Errorf("monthly=%v: the node was credited nothing for the 50 blocks it existed", monthly)
		}
	}
}

// Below the switch the bound still counts from the pool's last distribution,
// so blocks before v3.2.4 replay exactly as they were executed.
func TestRegistrationWindowOffKeepsTheOldBound(t *testing.T) {
	got, fair := registrationWindowCase(t, false, false)
	if !got.GT(fair) {
		t.Fatalf("below the switch the node was credited %s QOR, want the pre-v3.2.4 bound "+
			"(more than %s QOR): replay would diverge", qor(got), qor(fair))
	}
}
