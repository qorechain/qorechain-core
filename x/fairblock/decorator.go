package fairblock

import (
	sdk "github.com/cosmos/cosmos-sdk/types"
)

// FairBlockDecorator is the ante handler decorator reserved for FairBlock
// threshold identity-based encryption (tIBE).
//
// It is a pass-through, whether the module's enabled parameter is on or off:
// no transaction is decrypted, delayed or reordered, and enabling the module
// adds no front-running protection. Encrypted transactions are not supported
// by this release; a wallet or dApp must not rely on the parameter (or on
// the module's queries) as a sign that its transactions are hidden from
// validators before inclusion. The decorator is kept in the ante chain so a
// future release can implement decryption at the same place without
// reordering the chain.
type FairBlockDecorator struct {
	keeper FairBlockKeeper
}

// NewFairBlockDecorator creates a new FairBlock ante decorator.
func NewFairBlockDecorator(keeper FairBlockKeeper) FairBlockDecorator {
	return FairBlockDecorator{keeper: keeper}
}

// AnteHandle implements sdk.AnteDecorator. It always calls next, unchanged
// (see the type's comment): refusing transactions while enabled would halt
// every transaction on a chain whose governance turned the parameter on.
func (d FairBlockDecorator) AnteHandle(ctx sdk.Context, tx sdk.Tx, simulate bool, next sdk.AnteHandler) (sdk.Context, error) {
	if !d.keeper.IsEnabled(ctx) {
		return next(ctx, tx, simulate)
	}
	// Enabled or not, no decryption exists in this release.
	return next(ctx, tx, simulate)
}
