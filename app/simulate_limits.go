package app

import (
	"fmt"
	"sync/atomic"
	"time"

	storetypes "cosmossdk.io/store/types"

	"github.com/spf13/cast"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	servertypes "github.com/cosmos/cosmos-sdk/server/types"
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// Transaction simulation limits (node-local; no effect on consensus). A tx
// Simulate is served over gRPC, REST and ABCI query (CosmJS uses the last),
// and over ABCI it runs under the node's ABCI lock, which block execution
// shares, so no single simulation may run long.

// FlagSimulateTimeout is the app.toml key of the wall-clock limit of one
// simulation; "0s" disables it.
const FlagSimulateTimeout = "qorechain.simulate-timeout"

// DefaultSimulateTimeout is the limit when app.toml sets none.
const DefaultSimulateTimeout = 5 * time.Second

// ReadSimulateTimeout reads the [qorechain] simulate-timeout key; a missing
// or unparseable value, or a negative one, means the default.
func ReadSimulateTimeout(appOpts servertypes.AppOptions) time.Duration {
	if appOpts == nil {
		return DefaultSimulateTimeout
	}
	if v := appOpts.Get(FlagSimulateTimeout); v != nil {
		if d, err := cast.ToDurationE(v); err == nil && d >= 0 {
			return d
		}
	}
	return DefaultSimulateTimeout
}

// SimulateLimits, when set (by the full build), bounds a simulated
// transaction from its ante handler: the EVM runs under it are stopped at
// the earlier of the node's EVM deadline and deadline, and an EVM
// transaction asking for more gas than the node's query gas cap is refused.
// It runs only for ExecModeSimulate.
var SimulateLimits func(ctx sdk.Context, tx sdk.Tx, deadline time.Duration) (sdk.Context, error)

// SimulateSlot, when set (by the full build), takes one of the node's
// concurrent EVM query slots (json-rpc.evm-query-max-concurrent) for a tx
// Simulate over gRPC and REST, or refuses it with ResourceExhausted when
// every slot is taken. The returned function gives the slot back. ABCI
// /app/simulate runs one at a time under the ABCI lock and takes none.
var SimulateSlot func() (release func(), err error)

// simulateDeadline is the node's simulate-timeout, set when the app is built.
var simulateDeadline atomic.Int64

func setSimulateDeadline(d time.Duration) { simulateDeadline.Store(int64(d)) }

// simulateLimitsDecorator bounds a simulation while it runs, on both the
// gRPC/REST tx service and ABCI /app/simulate (both run the ante handler in
// ExecModeSimulate): from here on, the gas meter refuses (out of gas) any
// further gas once simulate-timeout has passed, so non-EVM work stops at its
// next metered step, and SimulateLimits stops the EVM at the deadline. Every
// other transaction passes through untouched.
type simulateLimitsDecorator struct{}

func (simulateLimitsDecorator) AnteHandle(ctx sdk.Context, tx sdk.Tx, simulate bool, next sdk.AnteHandler) (sdk.Context, error) {
	if ctx.ExecMode() == sdk.ExecModeSimulate {
		d := time.Duration(simulateDeadline.Load())
		if d > 0 {
			ctx = ctx.WithGasMeter(newDeadlineGasMeter(ctx.GasMeter(), time.Now().Add(d)))
		}
		if SimulateLimits != nil {
			var err error
			if ctx, err = SimulateLimits(ctx, tx, d); err != nil {
				return ctx, err
			}
		}
	}
	return next(ctx, tx, simulate)
}

// deadlineGasMeter refuses gas, as out of gas, past a deadline. Simulation
// only.
type deadlineGasMeter struct {
	storetypes.GasMeter
	deadline time.Time
}

func newDeadlineGasMeter(m storetypes.GasMeter, deadline time.Time) storetypes.GasMeter {
	return &deadlineGasMeter{GasMeter: m, deadline: deadline}
}

func (m *deadlineGasMeter) ConsumeGas(amount storetypes.Gas, descriptor string) {
	if time.Now().After(m.deadline) {
		panic(storetypes.ErrorOutOfGas{Descriptor: "simulation deadline (" + FlagSimulateTimeout + ")"})
	}
	m.GasMeter.ConsumeGas(amount, descriptor)
}

// simulateWithin runs a simulation and refuses its result when it took longer
// than limit (limit 0: no limit).
func simulateWithin(limit time.Duration, simulate func([]byte) (sdk.GasInfo, *sdk.Result, error)) func([]byte) (sdk.GasInfo, *sdk.Result, error) {
	if limit <= 0 {
		return simulate
	}
	return func(txBytes []byte) (sdk.GasInfo, *sdk.Result, error) {
		start := time.Now()
		gas, res, err := simulate(txBytes)
		if took := time.Since(start); took > limit {
			return gas, nil, status.Error(codes.DeadlineExceeded,
				fmt.Sprintf("simulation took %s, more than this node's limit of %s (%s)", took.Round(time.Millisecond), limit, FlagSimulateTimeout))
		}
		return gas, res, err
	}
}
