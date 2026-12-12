package app

import (
	"fmt"
	"strings"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// The v3.2.9 release handler (upgrade_v3_2_9.go, upgrade_v3_2_9_xvm.go)
// reaches several keeper steps through interface assertions or a package
// variable the full build sets, and skips a step whose keeper lacks it (the
// public build's stubs have none). In the full build a missing step would be
// a migration silently left out at the plan height, so they are resolved once
// at startup instead, as requireSVMKeeperCapabilities does for the SVM keeper:
// the full build refuses to start, naming each missing one. Added at the
// v3.2.9 final merge, which brought these steps together from several branches.

type pqcAddressCanonicalizer interface {
	CanonicalizeStoredAddresses(ctx sdk.Context) int
}

type stakingTierLockCanonicalizer interface {
	CanonicalizeLockAddresses(ctx sdk.Context) int
}

type licenseGranteeCanonicalizer interface {
	CanonicalizeGrantees(ctx sdk.Context) int
}

// requireV329HandlerCapabilities checks every keeper step of the v3.2.9
// handler that is reached by assertion. precompilesWired reports whether
// UpgradeV329CanonicalPrecompiles is set.
func requireV329HandlerCapabilities(pqc, stakingTier, license, bridge, crossVM any, precompilesWired, fullBuild bool) {
	if !fullBuild {
		return
	}
	var missing []string
	need := func(ok bool, what string) {
		if !ok {
			missing = append(missing, what)
		}
	}
	_, ok := pqc.(pqcAddressCanonicalizer)
	need(ok, fmt.Sprintf("PQC keeper %T: CanonicalizeStoredAddresses", pqc))
	_, ok = pqc.(pqcKEMSigningQuarantine)
	need(ok, fmt.Sprintf("PQC keeper %T: QuarantineKEMSigningRecords", pqc))
	_, ok = stakingTier.(stakingTierLockCanonicalizer)
	need(ok, fmt.Sprintf("stakingtier keeper %T: CanonicalizeLockAddresses", stakingTier))
	_, ok = license.(licenseGranteeCanonicalizer)
	need(ok, fmt.Sprintf("license keeper %T: CanonicalizeGrantees", license))
	_, ok = bridge.(legacyBridgeCloser)
	need(ok, fmt.Sprintf("bridge keeper %T: CloseLegacyOperationsV329", bridge))
	_, ok = crossVM.(queuedSVMCallFailer)
	need(ok, fmt.Sprintf("cross-VM keeper %T: FailQueuedSVMCallsV329", crossVM))
	// The escrow sweep reads what pending async
	// calls hold; without it a converted (planted) escrow would move every
	// coin, including what those calls hold, to the community pool.
	_, ok = crossVM.(escrowHeldReader)
	need(ok, fmt.Sprintf("cross-VM keeper %T: EscrowHeld", crossVM))
	need(precompilesWired, "UpgradeV329CanonicalPrecompiles (EVM precompile list step)")
	if len(missing) > 0 {
		panic("v3.2.9 release handler steps missing in the full build: " + strings.Join(missing, "; "))
	}
}
