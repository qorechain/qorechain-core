package app

import (
	"fmt"

	sdk "github.com/cosmos/cosmos-sdk/types"
)

// requirePriorRelease refuses a release handler unless the release it builds
// on is in this chain's state: either the earlier plan was applied here
// (x/upgrade recorded a done height for it), or the chain started with every
// one of that release's switches on (a fresh chain enables every released
// switch at genesis, and has no plan to record).
//
// WHY. Release order used to be assumed, not enforced
// (2026-08-24 v3.1.90 before v3.1.93; x/upgrade "binary updated before
// trigger"; the sign-bytes plan-name trap). A "v3.2.9" plan passed before, or
// instead of, "v3.2.8" would run the v3.2.9 code on a state with none of the
// v3.2.8 switches and report success. Refusing returns an error from the
// handler, which halts every node at the plan height with the state as it was
// (nothing of v3.2.9 written), where running would corrupt the state.
//
// The halt is not undone by governance: at the plan height no block is
// produced, so the plan can no longer be cancelled. Recovery is a coordinated
// restart of every validator on the previous binary with
// --unsafe-skip-upgrades <plan height>, then the missing release first. The
// real guard is before the vote: the mainnet proposal script
// (tools/mn-propose-329.sh) refuses while applied_plan/v3.2.8 is 0.
//
// Use it as the first statement of every release handler from v3.2.9 on:
//
//	if err := app.requirePriorRelease(ctx, UpgradeNameV3_2_8, pqctypes.ReleaseV3_2_8ProtocolFeatures); err != nil {
//		return fromVM, err
//	}
func (app *QoreChainApp) requirePriorRelease(ctx sdk.Context, name string, features []string) error {
	h, err := app.UpgradeKeeper.GetDoneHeight(ctx, name)
	if err != nil {
		return fmt.Errorf("prior release %s: reading its done height: %w", name, err)
	}
	if h > 0 {
		return nil
	}
	var off []string
	for _, f := range features {
		if !app.PQCKeeper.ProtocolFeatureEnabled(ctx, f) {
			off = append(off, f)
		}
	}
	if len(off) == 0 {
		return nil
	}
	return fmt.Errorf("refusing to apply this release: the %s upgrade was never applied on this chain "+
		"and %d of its %d protocol switches are off (first: %s); apply %s first",
		name, len(off), len(features), off[0], name)
}
