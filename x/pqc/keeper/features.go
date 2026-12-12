package keeper

import (
	"fmt"

	storetypes "cosmossdk.io/store/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// EnableProtocolFeature records a feature as enabled from this block on. It
// is called by the release upgrade handler at the plan height, and by
// InitGenesis on a chain that starts on this binary. Enabling twice is a
// no-op: the record is a set, not a counter.
func (k Keeper) EnableProtocolFeature(ctx sdk.Context, name string) error {
	if name == "" {
		return fmt.Errorf("protocol feature name is required")
	}
	ctx.KVStore(k.storeKey).Set(types.ProtocolFeatureKey(name), []byte{1})
	k.logger.Info("protocol feature enabled", "feature", name, "height", ctx.BlockHeight())
	return nil
}

// EnabledProtocolFeatures lists every enabled feature, in store order, for a
// genesis export. Nil when none is enabled, so the export omits the field the
// way a pre-upgrade genesis lacks it.
func (k Keeper) EnabledProtocolFeatures(ctx sdk.Context) []string {
	iter := storetypes.KVStorePrefixIterator(ctx.KVStore(k.storeKey), types.ProtocolFeaturePrefix)
	defer iter.Close()
	var out []string
	for ; iter.Valid(); iter.Next() {
		out = append(out, string(iter.Key()[len(types.ProtocolFeaturePrefix):]))
	}
	return out
}

// ProtocolFeatureEnabled reports whether a feature has been enabled. A missing
// record is "no", which is what keeps pre-upgrade blocks replaying under the
// historical behaviour.
//
// OFF THE GAS METER. The answer is consulted inside transaction execution
// (ante decorators, message handlers, the patched dependencies), and a
// metered store read charges gas: a follower on this binary reported 1,000
// more gas than the validators for the same transaction, and the block's
// state diverged with it. The record is a switch, not something the sender
// bought; it is read at no cost so that gas is identical on both sides of
// the switch.
func (k Keeper) ProtocolFeatureEnabled(ctx sdk.Context, name string) bool {
	free := ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
	return free.KVStore(k.storeKey).Has(types.ProtocolFeatureKey(name))
}
