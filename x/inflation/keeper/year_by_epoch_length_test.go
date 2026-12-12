package keeper

import (
	"context"
	"testing"

	"cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/inflation/types"
)

// FeatureInflationYearByEpochLength.

type yearBank struct{}

func (yearBank) MintCoins(context.Context, string, sdk.Coins) error { return nil }
func (yearBank) SendCoinsFromModuleToModule(context.Context, string, string, sdk.Coins) error {
	return nil
}
func (yearBank) GetSupply(context.Context, string) sdk.Coin {
	return sdk.NewCoin("uqor", math.NewInt(1_000_000_000_000))
}

func withYearByEpochLength(t *testing.T, on bool) {
	t.Helper()
	prev := YearByEpochLengthEnabled
	YearByEpochLengthEnabled = func(sdk.Context) bool { return on }
	t.Cleanup(func() { YearByEpochLengthEnabled = prev })
}

// runEpoch stores params with the given epoch length, puts the epoch counter
// one short of `epoch`, closes that epoch and returns the resulting info.
func runEpoch(t *testing.T, epochLength int64, epoch uint64, capped bool) types.EpochInfo {
	t.Helper()
	k, ctx := setupInflationKeeper(t)
	k.bankKeeper = yearBank{}
	p := types.DefaultParams()
	p.EpochLength = epochLength
	p.EmissionMode = types.EmissionModeFixed
	fixed := math.NewInt(1_000_000)
	p.FixedEpochEmission = &fixed
	c := mainnetCap
	p.MaxTotalEmission = &c
	if err := k.SetParams(ctx, p); err != nil {
		t.Fatal(err)
	}
	info := types.DefaultEpochInfo()
	info.CurrentEpoch = epoch - 1
	info.CurrentYear = 1
	info.BlockStart = 0
	if capped {
		info.TotalMinted = mainnetCap
	}
	if err := k.setEpochInfo(ctx, info); err != nil {
		t.Fatal(err)
	}
	ctx = ctx.WithBlockHeight(epochLength)
	if err := k.MintEpochEmission(ctx); err != nil {
		t.Fatal(err)
	}
	got := k.GetEpochInfo(ctx)
	if got.CurrentEpoch != epoch {
		t.Fatalf("epoch did not advance: got %d want %d", got.CurrentEpoch, epoch)
	}
	return got
}

func TestYearByEpochLength(t *testing.T) {
	for _, capped := range []bool{false, true} {
		name := "mint branch"
		if capped {
			name = "zero-emission branch"
		}
		t.Run(name, func(t *testing.T) {
			t.Run("gate off keeps the fixed 365", func(t *testing.T) {
				withYearByEpochLength(t, false)
				if got := runEpoch(t, 30, 365, capped); got.CurrentYear != 2 {
					t.Fatalf("epoch_length 30, epoch 365: year %d, want 2 (historical rule)", got.CurrentYear)
				}
			})
			t.Run("gate on uses epochs per year", func(t *testing.T) {
				withYearByEpochLength(t, true)
				if got := runEpoch(t, 30, 365, capped); got.CurrentYear != 1 {
					t.Fatalf("epoch_length 30, epoch 365: year %d, want 1", got.CurrentYear)
				}
				perYear := uint64(types.BlocksPerYear / 30)
				if got := runEpoch(t, 30, perYear, capped); got.CurrentYear != 2 {
					t.Fatalf("epoch_length 30, epoch %d: year %d, want 2", perYear, got.CurrentYear)
				}
			})
			t.Run("mainnet epoch length is unchanged", func(t *testing.T) {
				for _, on := range []bool{false, true} {
					withYearByEpochLength(t, on)
					if got := runEpoch(t, 43_200, 365, capped); got.CurrentYear != 2 {
						t.Fatalf("gate %v: epoch_length 43200, epoch 365: year %d, want 2", on, got.CurrentYear)
					}
					if got := runEpoch(t, 43_200, 364, capped); got.CurrentYear != 1 {
						t.Fatalf("gate %v: epoch_length 43200, epoch 364: year %d, want 1", on, got.CurrentYear)
					}
				}
			})
		})
	}
}
