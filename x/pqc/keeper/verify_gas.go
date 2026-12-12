package keeper

import (
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// VerifyGasCalibrated reports whether post-quantum verifications are priced
// at types.PQCVerifyGasCalibrated (FeaturePQCVerifyGasCalibrated, v3.2.7).
func (k Keeper) VerifyGasCalibrated(ctx sdk.Context) bool {
	return k.ProtocolFeatureEnabled(ctx, types.FeaturePQCVerifyGasCalibrated)
}

// PQCVerifyGas is the price of one verification on a path that has always
// charged one (the ante's hybrid and multisig verifications, the multisig
// member proofs): types.PQCVerifyGasCalibrated from the switch,
// types.PQCHybridVerifyGas below it.
func (k Keeper) PQCVerifyGas(ctx sdk.Context) uint64 {
	return types.PQCVerifyGas(k.VerifyGasCalibrated(ctx))
}

// ChargeVerifyFromSwitch charges n verifications at the calibrated price on
// a path that charged nothing for them before the switch (key registration,
// rotation and migration proofs). Below the switch it charges nothing, so
// history replays with the same gas.
func (k Keeper) ChargeVerifyFromSwitch(ctx sdk.Context, n int, descriptor string) {
	if n > 0 && k.VerifyGasCalibrated(ctx) {
		ctx.GasMeter().ConsumeGas(types.PQCVerifyGasCalibrated*uint64(n), descriptor)
	}
}
