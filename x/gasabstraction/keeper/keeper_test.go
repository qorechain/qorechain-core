package keeper

import (
	"testing"

	"cosmossdk.io/log"
	storetypes "cosmossdk.io/store/types"

	"github.com/cosmos/cosmos-sdk/testutil"

	"github.com/qorechain/qorechain-core/x/gasabstraction/types"
)

// TestSetConfigValidates checks SetConfig refuses a config whose
// conversion rate does not parse or is not positive, and writes nothing.
func TestSetConfigValidates(t *testing.T) {
	key := storetypes.NewKVStoreKey(types.StoreKey)
	ctx := testutil.DefaultContext(key, storetypes.NewTransientStoreKey("t_gasabs"))
	k := NewKeeper(nil, key, log.NewNopLogger())

	withToken := func() types.GasAbstractionConfig {
		cfg := types.DefaultGasAbstractionConfig()
		cfg.AcceptedTokens = append(cfg.AcceptedTokens, types.AcceptedFeeToken{Denom: "ibc/USDC", ConversionRate: "1.0"})
		return cfg
	}
	if err := k.SetConfig(ctx, withToken()); err != nil {
		t.Fatalf("default config refused: %v", err)
	}
	for _, rate := range []string{"0", "-1", "x"} {
		cfg := withToken()
		cfg.AcceptedTokens[1].ConversionRate = rate
		if err := k.SetConfig(ctx, cfg); err == nil {
			t.Errorf("rate %q stored", rate)
		}
	}
	if got := k.GetConfig(ctx).AcceptedTokens[1].ConversionRate; got != "1.0" {
		t.Fatalf("a refused config was written: rate %q", got)
	}
}
