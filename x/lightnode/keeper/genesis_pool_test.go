package keeper

import (
	"strings"
	"testing"

	sdkmath "cosmossdk.io/math"

	"github.com/qorechain/qorechain-core/x/lightnode/types"
)

// InitGenesis refuses a reward pool that commits more than the
// module account holds, and accepts one that fits.
func TestInitGenesisRewardPoolMustFitTheBalance(t *testing.T) {
	gs := *types.DefaultGenesisState()
	gs.RewardPool.Reserved = sdkmath.NewInt(600)
	gs.RewardPool.Payable = sdkmath.NewInt(300)
	gs.RewardPool.Outstanding = sdkmath.ZeroInt()

	k, ctx, bank := setupLightnodeKeeperWithBank(t)
	bank.set(moduleAddress().String(), sdkmath.NewInt(900))
	k.InitGenesis(ctx, gs)
	if got := k.GetRewardPool(ctx); !got.Reserved.Equal(sdkmath.NewInt(600)) {
		t.Fatalf("pool not stored: %+v", got)
	}

	k2, ctx2, bank2 := setupLightnodeKeeperWithBank(t)
	bank2.set(moduleAddress().String(), sdkmath.NewInt(899))
	func() {
		defer func() {
			r := recover()
			if r == nil || !strings.Contains(r.(string), "exceeds the module balance") {
				t.Fatalf("over-committed pool accepted (recover: %v)", r)
			}
		}()
		k2.InitGenesis(ctx2, gs)
	}()

	// The default genesis (all zero) fits an empty module account.
	k3, ctx3, _ := setupLightnodeKeeperWithBank(t)
	k3.InitGenesis(ctx3, *types.DefaultGenesisState())
}
