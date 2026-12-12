package types

import sdk "github.com/cosmos/cosmos-sdk/types"

// BridgeCaller is who an SVM call reached through the EVM bridge precompile
// (0x0901, crossvm-bridge-svm) acts for. The precompile sets it from the EVM
// frame's caller before the call leaves the EVM; nothing a transaction or a
// payload carries can set a context value.
type BridgeCaller uint8

const (
	// BridgeCallerNone: the call did not come through the EVM bridge.
	BridgeCallerNone BridgeCaller = iota
	// BridgeCallerContract: an EVM contract (code that is not an EIP-7702
	// designator) acting as itself, as a CosmWasm contract does.
	BridgeCallerContract
	// BridgeCallerAccount: an account with no code, or an EIP-7702-delegated
	// one. Its authority is a classical key, so the SVM acts for it only
	// within its SVM window's on-behalf budget.
	BridgeCallerAccount
)

type bridgeCallerKey struct{}

// WithBridgeCaller marks ctx as an SVM call made through the EVM bridge for
// a caller of kind c.
func WithBridgeCaller(ctx sdk.Context, c BridgeCaller) sdk.Context {
	return ctx.WithValue(bridgeCallerKey{}, c)
}

// BridgeCallerOf reports the bridge caller kind ctx carries.
func BridgeCallerOf(ctx sdk.Context) BridgeCaller {
	c, _ := ctx.Value(bridgeCallerKey{}).(BridgeCaller)
	return c
}

type bridgeStrictCPIKey struct{}

// BridgeStrictCPICheck admits a program a strict-CPI bridge call invoked
// (not built in): it must be on the "svm:" allowlist and pass the same
// call-time pin check as a program the bridge calls directly.
type BridgeStrictCPICheck func(program [32]byte) error

// WithBridgeStrictCPI marks ctx as a bridge call to a program in strict CPI
// mode (crossvm-bridge-svm): after the run, every program it invoked must be
// built in (the program loaders excepted) or pass check.
func WithBridgeStrictCPI(ctx sdk.Context, check BridgeStrictCPICheck) sdk.Context {
	return ctx.WithValue(bridgeStrictCPIKey{}, check)
}

// BridgeStrictCPIOf reports the strict-CPI check ctx carries, if any.
func BridgeStrictCPIOf(ctx sdk.Context) (BridgeStrictCPICheck, bool) {
	c, ok := ctx.Value(bridgeStrictCPIKey{}).(BridgeStrictCPICheck)
	return c, ok && c != nil
}
