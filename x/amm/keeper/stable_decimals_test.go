package keeper

import (
	"testing"

	"cosmossdk.io/math"
	storetypes "cosmossdk.io/store/types"

	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
)

func decimalsGate(t *testing.T, on bool) {
	t.Helper()
	prev := StablePoolEqualDecimalsEnabled
	StablePoolEqualDecimalsEnabled = func(sdk.Context) bool { return on }
	t.Cleanup(func() { StablePoolEqualDecimalsEnabled = prev })
}

func meta(base, display string, exp uint32) banktypes.Metadata {
	return banktypes.Metadata{Base: base, Display: display, DenomUnits: []*banktypes.DenomUnit{
		{Denom: base, Exponent: 0}, {Denom: display, Exponent: exp},
	}}
}

func tryCreate(e *ammEnv, creator sdk.AccAddress, a, b sdk.Coin, typ ammtypes.PoolType) error {
	fee := e.k.GetParams(e.ctx).PoolCreationFee
	e.bank.fund(creator.String(), a, b, sdk.NewCoin(sdk.DefaultBondDenom, fee))
	_, _, err := e.k.CreatePool(e.ctx, ammtypes.MsgCreatePool{
		Creator: creator.String(), PoolType: typ, InitialDepositA: a, InitialDepositB: b, AmplificationCoefficient: 100,
	})
	return err
}

// A stable_swap pool of uqor (6 decimals) and an 18-decimal
// token prices the pair on base units. The reporter's pool (800 QOR + 800
// TUSD at human 1:1) gave 10 QOR -> 4.936 TUSD and 5 TUSD -> 10.068 QOR.
// From amm-stable-pool-equal-decimals such a pool is refused at creation;
// below it, it is created and misprices exactly as reported.
func TestStablePoolNeedsEqualDecimals(t *testing.T) {
	fixedGates(t)
	sendGate(t, true)
	tusd := "erc20:0xTUSD"
	setup := func() (*ammEnv, sdk.AccAddress) {
		e := newAMMEnv(t)
		e.bank.metadata = map[string]banktypes.Metadata{
			"uqor":  meta("uqor", "qor", 6),
			tusd:    meta(tusd, "TUSD", 18),
			"uusdc": meta("uusdc", "usdc", 6),
		}
		return e, addr(0x31)
	}
	qor800 := coin("uqor", 800_000_000)
	tusd800 := bigCoin(tusd, "800000000000000000000")

	t.Run("on: mixed decimals refused, nothing moves", func(t *testing.T) {
		decimalsGate(t, true)
		e, lp := setup()
		if err := tryCreate(e, lp, qor800, tusd800, ammtypes.PoolTypeStableSwap); err == nil {
			t.Fatal("stable pool of 6- and 18-decimal denoms created")
		}
		if _, ok := e.k.GetPool(e.ctx, 1); ok {
			t.Fatal("a pool was written")
		}
	})
	t.Run("on: equal decimals, unknown decimals and constant product still work", func(t *testing.T) {
		decimalsGate(t, true)
		e, lp := setup()
		if err := tryCreate(e, lp, coin("uqor", 1_000_000_000), coin("uusdc", 1_000_000_000), ammtypes.PoolTypeStableSwap); err != nil {
			t.Fatalf("equal decimals refused: %v", err)
		}
		if err := tryCreate(e, lp, coin("uqor", 1_000_000_000), coin("unometa", 1_000_000_000), ammtypes.PoolTypeStableSwap); err != nil {
			t.Fatalf("unknown decimals refused: %v", err)
		}
		if err := tryCreate(e, lp, qor800, tusd800, ammtypes.PoolTypeConstantProduct); err != nil {
			t.Fatalf("constant product refused: %v", err)
		}
	})
	t.Run("on: a bank keeper without metadata refuses (fail closed)", func(t *testing.T) {
		decimalsGate(t, true)
		e, lp := setup()
		e.k.bank = bankWithoutMetadata{e.bank}
		if err := tryCreate(e, lp, coin("uqor", 1_000_000_000), coin("uusdc", 1_000_000_000), ammtypes.PoolTypeStableSwap); err == nil {
			t.Fatal("created a stable pool without being able to read metadata")
		}
	})
	t.Run("off: v3.2.8 behaviour, no metadata read, the reported mispricing", func(t *testing.T) {
		decimalsGate(t, false)
		e, lp := setup()
		e.k.bank = bankWithoutMetadata{e.bank} // proves nothing is read below the switch
		e.ctx = e.ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
		if err := tryCreate(e, lp, qor800, tusd800, ammtypes.PoolTypeStableSwap); err != nil {
			t.Fatalf("below the switch the v3.2.8 creation must replay: %v", err)
		}
		p := e.pool(t, 1)
		out, _, err := e.k.QuoteExactIn(e.ctx, p.ID, "uqor", math.NewInt(10_000_000))
		if err != nil {
			t.Fatalf("quote: %v", err)
		}
		// 10 QOR returns about 4.936 TUSD (half of par), as the reporter measured.
		lo, _ := math.NewIntFromString("4900000000000000000")
		hi, _ := math.NewIntFromString("4990000000000000000")
		t.Logf("10 QOR -> %s base units of the 18-decimal token", out)
		if out.LT(lo) || out.GT(hi) {
			t.Fatalf("10 QOR quoted %s", out)
		}
	})
}

// bankWithoutMetadata hides GetDenomMetaData from the keeper.
type bankWithoutMetadata struct{ *ledgerBank }

func (bankWithoutMetadata) GetDenomMetaData() {}
