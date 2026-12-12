package keeper

import (
	"slices"
	"testing"

	sdkmath "cosmossdk.io/math"

	"github.com/qorechain/qorechain-core/x/pqc/types"
)

// The EVMWindow query returns the whole scope the window was
// opened with, including validators, staking_validators and ibc_receivers.
func TestEVMWindowQueryReturnsScope(t *testing.T) {
	ctx, k := setupKeeper(t)
	addr := windowAddr()
	w := types.EVMAuthWindow{
		ExpiryHeight:      100,
		MaxTxs:            5,
		MaxValue:          sdkmath.NewInt(1000),
		UsedValue:         sdkmath.ZeroInt(),
		OpenedHeight:      uint64(ctx.BlockHeight()),
		AllowedTargets:    []string{"0x0000000000000000000000000000000000000805"},
		Validators:        []string{"0x63c0c19a282a1b52b07dd5a65b58948a07dae32b"},
		StakingValidators: []string{"qorvaloper1qqqsyqcyq5rqwzqfpg9scrgwpugpzysn3a9zz7"},
		IBCReceivers:      []string{"channel-0/cosmos1receiver"},
	}
	if err := k.SetEVMWindow(ctx, addr, w); err != nil {
		t.Fatal(err)
	}
	res, err := NewQueryServer(k).EVMWindow(ctx, &types.QueryEVMWindowRequest{Address: addr.String()})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Found ||
		!slices.Equal(res.AllowedTargets, w.AllowedTargets) ||
		!slices.Equal(res.Validators, w.Validators) ||
		!slices.Equal(res.StakingValidators, w.StakingValidators) ||
		!slices.Equal(res.IbcReceivers, w.IBCReceivers) {
		t.Fatalf("query does not return the window scope: %+v", res)
	}
}
