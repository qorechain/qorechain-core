package app

import (
	"fmt"
	"strings"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

// The app reaches several SVM keeper methods through interface assertions
// (the public build's stub keeper has none of them). A silent `if ok` would let
// a full build whose keeper (or its adapter) lacks one run without it: the
// custody cap would vanish, a release handler would skip its SVM migration.
// They are resolved once at startup instead; the full build panics when one is
// missing (the pattern of qcbEthUpdateCounterFor).

// svmCustodyRestrictor is the SVM custody cap (svm-lane-governed, v3.2.8).
type svmCustodyRestrictor interface {
	CustodyInflowRestriction() banktypes.SendRestrictionFn
}

// svmSignedCarrierAdmitter is the Solana admission the SVM ante decorator
// calls with the carrier's fee (svm-solana-signed-carrier-bound, v3.2.9).
type svmSignedCarrierAdmitter interface {
	AdmitSolanaTxFeeFor(ctx sdk.Context, relayer sdk.AccAddress, raw []byte, carrierFee sdk.Coins) (sdkmath.Int, error)
}

// What the SVM ante decorator and the Solana admission
// reach by assertion. A full-build keeper without one would skip a rule
// silently (the surcharge's one-transaction-per-carrier rule, every switch
// read as off), so it refuses to start instead.
type svmFeatureAnswerer interface {
	ProtocolFeatureEnabled(ctx sdk.Context, name string) bool
}

type svmSolanaAdmitter interface {
	AdmitSolanaTxFee(ctx sdk.Context, relayer sdk.AccAddress, raw []byte) (sdkmath.Int, error)
	CheckSolanaCarrierFee(ctx sdk.Context, carrierFee sdk.Coins, solanaPaid sdkmath.Int) error
}

type svmCarrierSurcharger interface {
	SettleSolanaCarrierAdmission(ctx sdk.Context, relayer sdk.AccAddress, raw []byte, carrierFee sdk.Coins, paid sdkmath.Int) (sdkmath.Int, error)
}

// svmWindowsWiring reports whether the keeper resolves SVM windows (its
// post-quantum keeper is a window keeper); without it every window key
// would act as its own Solana key.
type svmWindowsWiring interface {
	SolanaWindowsWired() bool
}

// svmCustodyRestrictionFor resolves the custody cap's bank send restriction:
// nil for the public build's stub keeper, a panic in the full build when the
// keeper has no CustodyInflowRestriction.
func svmCustodyRestrictionFor(k any, fullBuild bool) banktypes.SendRestrictionFn {
	if r, ok := k.(svmCustodyRestrictor); ok {
		return r.CustodyInflowRestriction()
	}
	if fullBuild {
		panic(fmt.Sprintf("svm keeper %T has no CustodyInflowRestriction: the SVM custody cap would not be enforced", k))
	}
	return nil
}

// requireSVMKeeperCapabilities checks, once at startup, every SVM keeper
// method a release handler reaches by assertion. The full build panics, naming
// each missing one; the public build (stub keeper) checks nothing.
func requireSVMKeeperCapabilities(k any, fullBuild bool) {
	if !fullBuild {
		return
	}
	var missing []string
	need := func(ok bool, what string) {
		if !ok {
			missing = append(missing, what)
		}
	}
	_, ok := k.(svmCustodyRestrictor)
	need(ok, "CustodyInflowRestriction (custody cap)")
	_, ok = k.(svmBytecodeMigrator)
	need(ok, "MigrateBytecodeOwnersV328 (v3.2.8 handler)")
	_, ok = k.(svmZeroLamportReporter)
	need(ok, "ReportZeroLamportAccountsV328 (v3.2.8 handler)")
	_, ok = k.(svmCustodyLiabilityInit)
	need(ok, "InitCustodyLiabilityV328 (v3.2.8 handler)")
	_, ok = k.(svmLoaderMigrator)
	need(ok, "MigrateProgramsToLoaderV329 (v3.2.9 handler)")
	_, ok = k.(svmOwnerIndexer)
	need(ok, "EnsureOwnerIndex (v3.2.9 handler)")
	_, ok = k.(svmSignedCarrierAdmitter)
	need(ok, "AdmitSolanaTxFeeFor (svm-solana-signed-carrier-bound)")
	_, ok = k.(svmFeatureAnswerer)
	need(ok, "ProtocolFeatureEnabled (SVM ante switches)")
	_, ok = k.(svmSolanaAdmitter)
	need(ok, "AdmitSolanaTxFee and CheckSolanaCarrierFee (svm-solana-wire-tx)")
	_, ok = k.(svmCarrierSurcharger)
	need(ok, "SettleSolanaCarrierAdmission (svm-solana-carrier-surcharge)")
	w, ok := k.(svmWindowsWiring)
	need(ok && w.SolanaWindowsWired(), "SolanaWindowsWired (SVM windows resolved by the post-quantum keeper)")
	if len(missing) > 0 {
		panic(fmt.Sprintf("svm keeper %T lacks %s", k, strings.Join(missing, ", ")))
	}
}
