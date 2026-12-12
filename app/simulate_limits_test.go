package app

import (
	"context"
	"errors"

	storetypes "cosmossdk.io/store/types"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

func TestSimulateTimeoutConfig(t *testing.T) {
	for in, want := range map[interface{}]time.Duration{nil: DefaultSimulateTimeout, "2s": 2 * time.Second, "0s": 0, "-1s": DefaultSimulateTimeout, "junk": DefaultSimulateTimeout} {
		opts := mapOpts{}
		if in != nil {
			opts[FlagSimulateTimeout] = in
		}
		if got := ReadSimulateTimeout(opts); got != want {
			t.Fatalf("%v: %s, want %s", in, got, want)
		}
	}
}

// A simulation past the limit is refused with DeadlineExceeded; one within
// it, or with the limit off, returns what it returned.
func TestSimulateWithin(t *testing.T) {
	slow := func([]byte) (sdk.GasInfo, *sdk.Result, error) {
		time.Sleep(60 * time.Millisecond)
		return sdk.GasInfo{GasUsed: 7}, &sdk.Result{}, nil
	}
	_, res, err := simulateWithin(20*time.Millisecond, slow)(nil)
	if res != nil || status.Code(err) != codes.DeadlineExceeded {
		t.Fatalf("past the limit: %v %v", res, err)
	}
	for _, limit := range []time.Duration{time.Second, 0} {
		g, res, err := simulateWithin(limit, slow)(nil)
		if err != nil || res == nil || g.GasUsed != 7 {
			t.Fatalf("limit %s: %v %v %v", limit, g, res, err)
		}
	}
	failing := func([]byte) (sdk.GasInfo, *sdk.Result, error) { return sdk.GasInfo{}, nil, errors.New("refused") }
	if _, _, err := simulateWithin(time.Second, failing)(nil); err == nil || err.Error() != "refused" {
		t.Fatalf("an error within the limit changed: %v", err)
	}
}

// The decorator applies SimulateLimits to simulations only.
func TestSimulateLimitsDecoratorSimulationOnly(t *testing.T) {
	prev := SimulateLimits
	defer func() { SimulateLimits = prev }()
	calls := 0
	SimulateLimits = func(ctx sdk.Context, _ sdk.Tx, _ time.Duration) (sdk.Context, error) { calls++; return ctx, nil }
	next := func(ctx sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) { return ctx, nil }
	for _, mode := range []sdk.ExecMode{sdk.ExecModeFinalize, sdk.ExecModeCheck, sdk.ExecModeReCheck, sdk.ExecModeSimulate} {
		if _, err := (simulateLimitsDecorator{}).AnteHandle(sdk.Context{}.WithExecMode(mode), nil, mode == sdk.ExecModeSimulate, next); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("SimulateLimits ran %d times, want only for the simulation", calls)
	}
}

// The simulation deadline is enforced while the simulation runs:
// past it the gas meter refuses further gas as out of gas.
func TestSimulateDeadlineGasMeter(t *testing.T) {
	prev := time.Duration(simulateDeadline.Load())
	defer setSimulateDeadline(prev)
	setSimulateDeadline(30 * time.Millisecond)
	var got sdk.Context
	next := func(ctx sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) { got = ctx; return ctx, nil }
	ctx := sdk.Context{}.WithContext(context.Background()).WithExecMode(sdk.ExecModeSimulate).WithGasMeter(storetypes.NewGasMeter(1_000_000))
	if _, err := (simulateLimitsDecorator{}).AnteHandle(ctx, nil, true, next); err != nil {
		t.Fatal(err)
	}
	got.GasMeter().ConsumeGas(10, "before")
	time.Sleep(40 * time.Millisecond)
	defer func() {
		r := recover()
		if _, ok := r.(storetypes.ErrorOutOfGas); !ok {
			t.Fatalf("past the deadline: %v, want out of gas", r)
		}
	}()
	got.GasMeter().ConsumeGas(10, "after")
	t.Fatal("gas accepted past the deadline")
}

// Outside a simulation the meter is never wrapped.
func TestSimulateDeadlineNotOutsideSimulation(t *testing.T) {
	prev := time.Duration(simulateDeadline.Load())
	defer setSimulateDeadline(prev)
	setSimulateDeadline(time.Nanosecond)
	meter := storetypes.NewGasMeter(1_000_000)
	var got sdk.Context
	next := func(ctx sdk.Context, _ sdk.Tx, _ bool) (sdk.Context, error) { got = ctx; return ctx, nil }
	for _, mode := range []sdk.ExecMode{sdk.ExecModeFinalize, sdk.ExecModeCheck, sdk.ExecModeReCheck} {
		if _, err := (simulateLimitsDecorator{}).AnteHandle(sdk.Context{}.WithExecMode(mode).WithGasMeter(meter), nil, false, next); err != nil {
			t.Fatal(err)
		}
		if got.GasMeter() != meter {
			t.Fatalf("mode %d: the gas meter was wrapped", mode)
		}
	}
}

// A tx Simulate over the tx service takes one of the node's EVM
// query slots (SimulateSlot, set by the full build) and is refused, before
// any decoding or execution, when none is free; the slot is given back when
// the simulation returns.
func TestSimulateTakesASlot(t *testing.T) {
	prev := SimulateSlot
	defer func() { SimulateSlot = prev }()
	free, released := 1, 0
	SimulateSlot = func() (func(), error) {
		if free == 0 {
			return nil, status.Error(codes.ResourceExhausted, "busy")
		}
		free--
		return func() { free++; released++ }, nil
	}
	ran := 0
	srv := simulateRefusalServer{simulate: func([]byte) (sdk.GasInfo, *sdk.Result, error) {
		ran++
		return sdk.GasInfo{}, nil, errors.New("refused")
	}}
	_, _ = srv.Simulate(context.Background(), nil)
	if released != 1 || free != 1 {
		t.Fatalf("the slot was not given back: free %d released %d", free, released)
	}
	free = 0
	if _, err := srv.Simulate(context.Background(), nil); status.Code(err) != codes.ResourceExhausted {
		t.Fatalf("with no slot free: %v, want ResourceExhausted", err)
	}
	if ran != 0 {
		t.Fatalf("a refused simulation ran %d times", ran)
	}
}
