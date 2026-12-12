package keeper

import (
	"errors"
	"testing"

	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
	gatypes "github.com/qorechain/qorechain-core/x/gasabstraction/types"
)

// Fee pricing against real pools. The gas abstraction fee path
// prices an amm_twap fee token from the pool's running average of its reserve
// ratio; this harness drives the average with real swaps and real EndBlocks
// and compares it with the pool's own quote.

// feePricingCfg lists denom as an amm_twap fee token on pool, with the
// reporter's limits: 3% premium, 2,000 bps deviation, 100,000,000 depth.
func feePricingCfg(denom string, pool uint64) (gatypes.GasAbstractionConfig, gatypes.AcceptedFeeToken) {
	cfg := gatypes.DefaultGasAbstractionConfig()
	tok := gatypes.AcceptedFeeToken{
		Denom: denom, ConversionRate: "1", PriceSource: gatypes.PriceSourceAMMTWAP,
		PoolID: pool, MinLiquidity: "100000000", MaxDeviationBps: 2_000,
	}
	cfg.AcceptedTokens = append(cfg.AcceptedTokens, tok)
	cfg.PremiumBps = 300
	return cfg, tok
}

// skewAndAverage swaps uqorIn uqor into the pool and lets the average follow
// for blocks EndBlocks.
func (e *ammEnv) skewAndAverage(t *testing.T, pool uint64, denomOut string, uqorIn int64, blocks int) {
	t.Helper()
	trader := addr(0xB7)
	e.bank.fund(trader.String(), coin("uqor", uqorIn))
	if _, err := e.k.SwapExactIn(e.ctx, ammtypes.MsgSwapExactIn{
		Sender: trader.String(), PoolID: pool, TokenIn: coin("uqor", uqorIn), DenomOut: denomOut, MinOut: math.ZeroInt(),
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < blocks; i++ {
		e.ctx = e.ctx.WithBlockHeight(e.ctx.BlockHeight() + 1)
		if err := e.k.EndBlock(e.ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// The reported run: a stable_swap pool (A = 5,000, 1e9 of each side) skewed by
// a 50,000,000 uqor swap, 60 blocks of averaging, then a 400,000-unit fee.
// Below the switch the fee is valued from the skewed reserve ratio, above what
// the pool pays for it; with the switch the pool is refused.
func TestFeePricingReporterStableSwap(t *testing.T) {
	fixedGates(t)
	e := newAMMEnv(t)
	e.createPool(t, addr(0x01), coin("ufee", 1_000_000_000), coin("uqor", 1_000_000_000), ammtypes.PoolTypeStableSwap, 5_000)
	if err := e.k.EndBlock(e.ctx); err != nil { // the balanced baseline: average 1.0
		t.Fatal(err)
	}
	e.skewAndAverage(t, 1, "ufee", 50_000_000, 60)
	cfg, tok := feePricingCfg("ufee", 1)
	fee := math.NewInt(400_000)

	quote, _, err := e.k.QuoteExactIn(e.ctx, 1, "ufee", fee)
	if err != nil {
		t.Fatal(err)
	}
	rate, err := gatypes.ResolveRate(e.ctx, cfg, tok, e.k)
	if err != nil {
		t.Fatalf("below the switch the stable pool prices fees: %v", err)
	}
	old := gatypes.NativeValue(fee, rate, cfg.PremiumBps)
	if !old.GT(quote) {
		t.Fatalf("expected the historical value %s above the pool's quote %s (rate %s)", old, quote, rate)
	}
	t.Logf("historical value %s uqor, pool quote %s uqor, rate %s", old, quote, rate)

	if _, err := gatypes.ResolveFeeRate(e.ctx, cfg, tok, e.k); !errors.Is(err, gatypes.ErrConversionFailed) {
		t.Fatalf("with the switch: got %v, want ErrConversionFailed", err)
	}
}

// A constant_product pool still prices fees with the switch, at the lower of
// the average and the pool's quote for the amount, less the premium; the
// float never pays more than the pool would.
func TestFeePricingConstantProductAtTheLowerOfAverageAndQuote(t *testing.T) {
	fixedGates(t)
	for _, tc := range []struct {
		name   string
		uqorIn int64 // skew before averaging; 0 = balanced
		blocks int
		fee    int64
	}{
		{"balanced, small fee", 0, 5, 400_000},
		{"balanced, large fee", 0, 5, 20_000_000},
		{"skewed, average lagging", 50_000_000, 10, 400_000},
		{"skewed, average caught up", 50_000_000, 600, 400_000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newAMMEnv(t)
			e.createPool(t, addr(0x01), coin("ufee", 1_000_000_000), coin("uqor", 1_000_000_000), ammtypes.PoolTypeConstantProduct, 0)
			if tc.uqorIn > 0 {
				e.skewAndAverage(t, 1, "ufee", tc.uqorIn, tc.blocks)
			} else {
				for i := 0; i < tc.blocks; i++ {
					if err := e.k.EndBlock(e.ctx); err != nil {
						t.Fatal(err)
					}
				}
			}
			cfg, tok := feePricingCfg("ufee", 1)
			fee := math.NewInt(tc.fee)

			rate, err := gatypes.ResolveFeeRate(e.ctx, cfg, tok, e.k)
			if err != nil {
				t.Fatal(err)
			}
			if old, _ := gatypes.ResolveRate(e.ctx, cfg, tok, e.k); !old.Equal(rate) {
				t.Fatalf("constant_product rate changed with the switch: %s vs %s", rate, old)
			}
			quote, _, err := e.k.QuoteExactIn(e.ctx, 1, "ufee", fee)
			if err != nil {
				t.Fatal(err)
			}
			got, err := gatypes.FeeValue(e.ctx, cfg, tok, fee, rate, e.k)
			if err != nil {
				t.Fatal(err)
			}
			keep := math.LegacyNewDecWithPrec(97, 2)
			base := math.LegacyNewDecFromInt(fee).Mul(rate)
			if q := math.LegacyNewDecFromInt(quote); q.LT(base) {
				base = q
			}
			if want := base.Mul(keep).TruncateInt(); !got.Equal(want) {
				t.Fatalf("value %s, want min(avg, quote) x 0.97 = %s", got, want)
			}
			if got.GT(quote) || got.GT(gatypes.NativeValue(fee, rate, cfg.PremiumBps)) {
				t.Fatalf("value %s above the quote %s or the average value", got, quote)
			}
		})
	}
}

// The quote is a read: it leaves the pool as it was and costs the same gas
// every time it is asked in the same state (simulation, CheckTx, delivery).
func TestFeePricingQuoteIsAReadWithStableGas(t *testing.T) {
	fixedGates(t)
	e := newAMMEnv(t)
	e.createPool(t, addr(0x01), coin("ufee", 1_000_000_000), coin("uqor", 1_000_000_000), ammtypes.PoolTypeConstantProduct, 0)
	if err := e.k.EndBlock(e.ctx); err != nil {
		t.Fatal(err)
	}
	cfg, tok := feePricingCfg("ufee", 1)
	before := e.pool(t, 1)
	var gas [2]uint64
	for i := range gas {
		ctx := e.ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
		rate, err := gatypes.ResolveFeeRate(ctx, cfg, tok, e.k)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := gatypes.FeeValue(ctx, cfg, tok, math.NewInt(400_000), rate, e.k); err != nil {
			t.Fatal(err)
		}
		gas[i] = ctx.GasMeter().GasConsumed()
	}
	if gas[0] != gas[1] || gas[0] == 0 {
		t.Fatalf("gas %d then %d", gas[0], gas[1])
	}
	after := e.pool(t, 1)
	if !after.ReserveA.Equal(before.ReserveA) || !after.ReserveB.Equal(before.ReserveB) || !after.WeightedAvgPrice.Equal(before.WeightedAvgPrice) {
		t.Fatal("quoting moved the pool")
	}
	e.checkBooks(t)
}
