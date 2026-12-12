package keeper

import (
	"errors"
	"testing"

	"cosmossdk.io/math"

	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"

	ammtypes "github.com/qorechain/qorechain-core/x/amm/types"
)

// sendGate sets the amm-respects-send-enabled switch for one test.
func sendGate(t *testing.T, on bool) {
	t.Helper()
	prev := SendEnabledGateEnabled
	SendEnabledGateEnabled = func(sdk.Context) bool { return on }
	t.Cleanup(func() { SendEnabledGateEnabled = prev })
}

// sendDisabledEnv has one constant-product uatom/uqor pool with liquidity held
// by lp, a trader holding both denoms, and then uatom transfers disabled.
func sendDisabledEnv(t *testing.T) (*ammEnv, sdk.AccAddress, sdk.AccAddress) {
	t.Helper()
	fixedGates(t)
	e := newAMMEnv(t)
	lp, trader := addr(0x01), addr(0x02)
	e.createPool(t, lp, coin("uatom", 1_000_000_000), coin("uqor", 1_000_000_000), ammtypes.PoolTypeConstantProduct, 0)
	e.bank.fund(trader.String(), coin("uatom", 10_000_000), coin("uqor", 10_000_000))
	e.bank.sendDisabled = map[string]bool{"uatom": true}
	return e, lp, trader
}

// Every AMM path that moves a coin of a send-disabled denom, on either leg.
func ammOpsOnDisabledDenom(e *ammEnv, lp, trader sdk.AccAddress) map[string]func(sdk.Context) error {
	return map[string]func(sdk.Context) error{
		"create pool with a disabled denom": func(ctx sdk.Context) error {
			e.bank.fund(trader.String(), coin("uatom", 5_000_000), coin("uusdc", 5_000_000), sdk.NewCoin("uqor", e.k.GetParams(ctx).PoolCreationFee))
			_, _, err := e.k.CreatePool(ctx, ammtypes.MsgCreatePool{
				Creator: trader.String(), PoolType: ammtypes.PoolTypeConstantProduct,
				InitialDepositA: coin("uatom", 5_000_000), InitialDepositB: coin("uusdc", 5_000_000),
			})
			return err
		},
		"add liquidity": func(ctx sdk.Context) error {
			_, err := e.k.AddLiquidity(ctx, ammtypes.MsgAddLiquidity{
				Sender: trader.String(), PoolID: 1, AmountA: coin("uatom", 1_000_000), AmountB: coin("uqor", 1_000_000),
				MinLPOut: math.ZeroInt(),
			})
			return err
		},
		"remove liquidity": func(ctx sdk.Context) error {
			_, _, err := e.k.RemoveLiquidity(ctx, ammtypes.MsgRemoveLiquidity{
				Sender: lp.String(), PoolID: 1, LPAmount: math.NewInt(1_000_000),
				MinAmountA: math.ZeroInt(), MinAmountB: math.ZeroInt(),
			})
			return err
		},
		"swap exact in, disabled denom in": func(ctx sdk.Context) error {
			_, err := e.k.SwapExactIn(ctx, ammtypes.MsgSwapExactIn{
				Sender: trader.String(), PoolID: 1, TokenIn: coin("uatom", 1_000_000), DenomOut: "uqor", MinOut: math.ZeroInt(),
			})
			return err
		},
		"swap exact in, disabled denom out": func(ctx sdk.Context) error {
			_, err := e.k.SwapExactIn(ctx, ammtypes.MsgSwapExactIn{
				Sender: trader.String(), PoolID: 1, TokenIn: coin("uqor", 1_000_000), DenomOut: "uatom", MinOut: math.ZeroInt(),
			})
			return err
		},
		"swap exact out, disabled denom out": func(ctx sdk.Context) error {
			_, err := e.k.SwapExactOut(ctx, ammtypes.MsgSwapExactOut{
				Sender: trader.String(), PoolID: 1, DenomIn: "uqor", TokenOut: coin("uatom", 100_000), MaxIn: math.NewInt(10_000_000),
			})
			return err
		},
		"swap exact out, disabled denom in": func(ctx sdk.Context) error {
			_, err := e.k.SwapExactOut(ctx, ammtypes.MsgSwapExactOut{
				Sender: trader.String(), PoolID: 1, DenomIn: "uatom", TokenOut: coin("uqor", 100_000), MaxIn: math.NewInt(10_000_000),
			})
			return err
		},
	}
}

func TestAMMRefusesSendDisabledDenom(t *testing.T) {
	e, lp, trader := sendDisabledEnv(t)
	sendGate(t, true)
	for name, op := range ammOpsOnDisabledDenom(e, lp, trader) {
		t.Run(name, func(t *testing.T) {
			before := e.bank.balance(trader.String())
			err := e.tx(op)
			if !errors.Is(err, banktypes.ErrSendDisabled) {
				t.Fatalf("want ErrSendDisabled, got %v", err)
			}
			if name != "create pool with a disabled denom" && !e.bank.balance(trader.String()).Equal(before) {
				t.Fatalf("trader balance moved: %s -> %s", before, e.bank.balance(trader.String()))
			}
			e.checkBooks(t)
		})
	}
}

// Below the switch the historical behaviour is kept: the same operations go
// through.
func TestAMMSendDisabledBelowSwitch(t *testing.T) {
	e, lp, trader := sendDisabledEnv(t)
	sendGate(t, false)
	for name, op := range ammOpsOnDisabledDenom(e, lp, trader) {
		t.Run(name, func(t *testing.T) {
			if err := e.tx(op); err != nil {
				t.Fatalf("historical path refused: %v", err)
			}
		})
	}
	e.checkBooks(t)
}

// A pool whose denoms are both transferable is unaffected by the switch.
func TestAMMSendEnabledDenomsUnaffected(t *testing.T) {
	e, _, trader := sendDisabledEnv(t)
	sendGate(t, true)
	e.bank.sendDisabled = nil
	if err := e.tx(func(ctx sdk.Context) error {
		_, err := e.k.SwapExactIn(ctx, ammtypes.MsgSwapExactIn{
			Sender: trader.String(), PoolID: 1, TokenIn: coin("uqor", 1_000_000), DenomOut: "uatom", MinOut: math.ZeroInt(),
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	e.checkBooks(t)
}

// A bank keeper that cannot say whether sending is enabled refuses (fail
// closed) once the switch is on.
func TestAMMSendGateFailsClosedWithoutChecker(t *testing.T) {
	sendGate(t, true)
	k := Keeper{bank: noSendCheckBank{}}
	if err := k.requireSendEnabled(sdk.Context{}, "uqor"); !errors.Is(err, banktypes.ErrSendDisabled) {
		t.Fatalf("want ErrSendDisabled, got %v", err)
	}
	sendGate(t, false)
	if err := k.requireSendEnabled(sdk.Context{}, "uqor"); err != nil {
		t.Fatalf("below the switch nothing is checked: %v", err)
	}
}

type noSendCheckBank struct{ bankKeeper }
