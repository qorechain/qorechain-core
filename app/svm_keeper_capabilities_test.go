package app

import (
	"context"
	"strings"
	"testing"

	sdkmath "cosmossdk.io/math"
	sdk "github.com/cosmos/cosmos-sdk/types"
	banktypes "github.com/cosmos/cosmos-sdk/x/bank/types"
)

type capsKeeper struct{}

func (capsKeeper) CustodyInflowRestriction() banktypes.SendRestrictionFn {
	return func(_ context.Context, _, to sdk.AccAddress, amt sdk.Coins) (sdk.AccAddress, error) { return to, nil }
}
func (capsKeeper) MigrateBytecodeOwnersV328(sdk.Context) (int, error)   { return 0, nil }
func (capsKeeper) ReportZeroLamportAccountsV328(sdk.Context) int        { return 0 }
func (capsKeeper) InitCustodyLiabilityV328(sdk.Context)                 {}
func (capsKeeper) MigrateProgramsToLoaderV329(sdk.Context) (int, error) { return 0, nil }
func (capsKeeper) EnsureOwnerIndex(sdk.Context) (int, error)            { return 0, nil }
func (capsKeeper) AdmitSolanaTxFeeFor(sdk.Context, sdk.AccAddress, []byte, sdk.Coins) (sdkmath.Int, error) {
	return sdkmath.ZeroInt(), nil
}

func (capsKeeper) ProtocolFeatureEnabled(sdk.Context, string) bool { return true }
func (capsKeeper) AdmitSolanaTxFee(sdk.Context, sdk.AccAddress, []byte) (sdkmath.Int, error) {
	return sdkmath.ZeroInt(), nil
}
func (capsKeeper) CheckSolanaCarrierFee(sdk.Context, sdk.Coins, sdkmath.Int) error { return nil }
func (capsKeeper) SettleSolanaCarrierAdmission(sdk.Context, sdk.AccAddress, []byte, sdk.Coins, sdkmath.Int) (sdkmath.Int, error) {
	return sdkmath.ZeroInt(), nil
}
func (capsKeeper) SolanaWindowsWired() bool { return true }

// A keeper that lost one of the ante's methods, or whose
// windows are not wired, refuses to start.
type noSurchargeKeeper struct{ capsKeeper }

func (noSurchargeKeeper) SettleSolanaCarrierAdmission() {}

type noFeaturesKeeper struct{ capsKeeper }

func (noFeaturesKeeper) ProtocolFeatureEnabled() {}

type unwiredWindowsKeeper struct{ capsKeeper }

func (unwiredWindowsKeeper) SolanaWindowsWired() bool { return false }

// partialKeeper has every method but the custody cap.
type partialKeeper struct{}

func (partialKeeper) MigrateBytecodeOwnersV328(sdk.Context) (int, error)   { return 0, nil }
func (partialKeeper) ReportZeroLamportAccountsV328(sdk.Context) int        { return 0 }
func (partialKeeper) InitCustodyLiabilityV328(sdk.Context)                 {}
func (partialKeeper) MigrateProgramsToLoaderV329(sdk.Context) (int, error) { return 0, nil }
func (partialKeeper) EnsureOwnerIndex(sdk.Context) (int, error)            { return 0, nil }
func (partialKeeper) AdmitSolanaTxFeeFor(sdk.Context, sdk.AccAddress, []byte, sdk.Coins) (sdkmath.Int, error) {
	return sdkmath.ZeroInt(), nil
}

// unboundKeeper has every method but the signed carrier bound's admission.
type unboundKeeper struct{ capsKeeper }

func (unboundKeeper) AdmitSolanaTxFeeFor() {}

func mustPanic(t *testing.T, want string, f func()) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("no panic (want %q)", want)
		}
		if s, _ := r.(string); !strings.Contains(s, want) {
			t.Fatalf("panic %v, want %q", r, want)
		}
	}()
	f()
}

// The SVM custody cap and the release handlers' SVM steps are resolved at
// startup: a full-build keeper that lacks one refuses to start instead of
// running without it; the public stub keeper gets nothing and passes.
func TestSVMKeeperCapabilitiesResolvedAtStartup(t *testing.T) {
	if svmCustodyRestrictionFor(capsKeeper{}, true) == nil {
		t.Fatal("a keeper with the cap must give its restriction")
	}
	if svmCustodyRestrictionFor(struct{}{}, false) != nil {
		t.Fatal("the public stub keeper has no cap")
	}
	mustPanic(t, "custody cap", func() { svmCustodyRestrictionFor(partialKeeper{}, true) })
	requireSVMKeeperCapabilities(capsKeeper{}, true)
	requireSVMKeeperCapabilities(struct{}{}, false)
	mustPanic(t, "CustodyInflowRestriction", func() { requireSVMKeeperCapabilities(partialKeeper{}, true) })
	mustPanic(t, "MigrateProgramsToLoaderV329", func() { requireSVMKeeperCapabilities(struct{}{}, true) })
	mustPanic(t, "AdmitSolanaTxFeeFor", func() { requireSVMKeeperCapabilities(unboundKeeper{}, true) })
	mustPanic(t, "SettleSolanaCarrierAdmission", func() { requireSVMKeeperCapabilities(noSurchargeKeeper{}, true) })
	mustPanic(t, "ProtocolFeatureEnabled", func() { requireSVMKeeperCapabilities(noFeaturesKeeper{}, true) })
	mustPanic(t, "SolanaWindowsWired", func() { requireSVMKeeperCapabilities(unwiredWindowsKeeper{}, true) })
}
